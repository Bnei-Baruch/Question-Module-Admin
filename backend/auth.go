package main

import (
	"cmp"
	"context"
	"errors"
	"log/slog"
	"net/http"
	"slices"
	"strings"

	"github.com/coreos/go-oidc/v3/oidc"
)

type Claims struct {
	Sub         string `json:"sub"`
	Exp         int64  `json:"exp"`
	Name        string `json:"name"`
	GivenName   string `json:"given_name"`
	FamilyName  string `json:"family_name"`
	RealmAccess struct {
		Roles []string `json:"roles"`
	} `json:"realm_access"`
}

// FullName is the first and the last name of the account.
func (c *Claims) FullName() string {
	full := strings.Join(strings.Fields(c.GivenName+" "+c.FamilyName), " ")
	return cmp.Or(full, strings.TrimSpace(c.Name))
}

type Auth struct {
	verifiers  []*oidc.IDTokenVerifier
	userRoles  []string // one of them is required for every request
	adminRoles []string // empty: every user is an operator
}

func NewAuth(issuers, userRoles, adminRoles []string) *Auth {
	a := &Auth{userRoles: userRoles, adminRoles: adminRoles}
	for _, issuer := range issuers {
		// The keys are loaded on demand, so the service starts even if Keycloak is down.
		keys := oidc.NewRemoteKeySet(context.Background(), issuer+"/protocol/openid-connect/certs")
		a.verifiers = append(a.verifiers, oidc.NewVerifier(issuer, keys, &oidc.Config{SkipClientIDCheck: true}))
	}
	return a
}

var (
	errBadToken = errors.New("invalid or expired access token")
	errNoKeys   = errors.New("authorization service is unavailable")
)

func (a *Auth) verify(ctx context.Context, raw string) (*Claims, error) {
	result := errBadToken
	for _, v := range a.verifiers {
		token, err := v.Verify(ctx, raw)
		if err != nil {
			if strings.Contains(err.Error(), "fetching keys") {
				slog.Error("token keys", "err", err)
				result = errNoKeys
			}
			continue
		}
		var c Claims
		if err := token.Claims(&c); err == nil && c.Sub != "" {
			return &c, nil
		}
	}
	return nil, result
}

func (c *Claims) hasRole(roles []string) bool {
	return slices.ContainsFunc(roles, func(role string) bool { return slices.Contains(c.RealmAccess.Roles, role) })
}

type claimsKey struct{}

func claimsOf(r *http.Request) *Claims { return r.Context().Value(claimsKey{}).(*Claims) }

// User lets in everyone with a valid token and one of the user roles.
func (a *Auth) User(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		scheme, raw, _ := strings.Cut(r.Header.Get("Authorization"), " ")
		if !strings.EqualFold(scheme, "bearer") {
			writeError(w, http.StatusUnauthorized, "no access token")
			return
		}
		claims, err := a.verify(r.Context(), strings.TrimSpace(raw))
		switch {
		case errors.Is(err, errNoKeys):
			writeError(w, http.StatusServiceUnavailable, err.Error())
		case err != nil:
			writeError(w, http.StatusUnauthorized, err.Error())
		case !claims.hasRole(a.userRoles):
			slog.Warn("no user role", "path", r.URL.Path, "sub", claims.Sub)
			writeError(w, http.StatusForbidden, "the account is not approved yet")
		default:
			next(w, r.WithContext(context.WithValue(r.Context(), claimsKey{}, claims)))
		}
	}
}

// Operator additionally requires one of the admin roles, if they are configured.
func (a *Auth) Operator(next http.HandlerFunc) http.HandlerFunc {
	return a.User(func(w http.ResponseWriter, r *http.Request) {
		if len(a.adminRoles) > 0 && !claimsOf(r).hasRole(a.adminRoles) {
			writeError(w, http.StatusForbidden, "operator role is required")
			return
		}
		next(w, r)
	})
}
