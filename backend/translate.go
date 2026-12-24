package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
)

const googleTranslateURL = "https://translation.googleapis.com/language/translate/v2"

func googleTranslate(url, key string) func(context.Context, string) (string, error) {
	return func(ctx context.Context, text string) (string, error) {
		if key == "" {
			return "", errors.New("GOOGLE_TRANSLATE_API_KEY is not set")
		}
		body, _ := json.Marshal(map[string]string{"q": text, "target": "he", "format": "text"})
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(body))
		if err != nil {
			return "", err
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("X-Goog-Api-Key", key) // not in the URL: it would get into error logs
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			return "", err
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			return "", fmt.Errorf("google translate: %s", res.Status)
		}
		var out struct {
			Data struct {
				Translations []struct {
					TranslatedText string `json:"translatedText"`
				} `json:"translations"`
			} `json:"data"`
		}
		if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
			return "", err
		}
		if len(out.Data.Translations) == 0 {
			return "", errors.New("google translate: empty answer")
		}
		return out.Data.Translations[0].TranslatedText, nil
	}
}
