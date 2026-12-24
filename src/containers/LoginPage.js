import React, { useEffect } from 'react';
import { useAuth } from 'react-oidc-context';
import { useLocation, useNavigate } from 'react-router-dom';
import LoginT from 'components/LoginT';
import LoadingT from 'components/LoadingT';

export default function LoginPage() {
  const { isLoading, isAuthenticated, signinRedirect } = useAuth();
  const navigate = useNavigate();
  const { pathname } = useLocation();

  useEffect(() => {
    // Private pages show this one until the user is loaded, they must stay where they are.
    if (!isLoading && isAuthenticated && pathname === '/login') {
      navigate('/orginaizer');
    }
  }, [isLoading, isAuthenticated, pathname, navigate]);

  const onLoginClick = event => {
    event.preventDefault();
    signinRedirect();
  };

  if (isLoading) return <LoadingT />;

  return (
    <div style={{ height: '100%' }}>
      <LoginT onLoginClick={onLoginClick} />
    </div>
  );
}
