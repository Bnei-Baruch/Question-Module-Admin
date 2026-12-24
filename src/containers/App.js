import React, { useEffect } from 'react';
import { useSelector } from 'react-redux';
import { Routes, Route, Navigate } from 'react-router-dom';
import { createTheme, ThemeProvider } from '@mui/material/styles';
import BusyIndicator from '../components/BusyIndicator';
import NotificationDialog from '../components/NotificationDialog';
import Header from 'containers/Header';
import LoginPage from 'containers/LoginPage';
import CallbackPage from 'containers/CallbackPage';
import Orginaizer from 'components/Orginazer';
import Rav from 'components/Rav';
import Speaker from 'components/Speaker';
import { startLive, openEvent } from 'utils/live';

const theme = createTheme();

// The store holds a plain copy of the OIDC user, without its `expired` getter.
const isSignedIn = user => !!user && user.expires_at * 1000 > Date.now();

function PrivateRoute({ element: Element }) {
  const user = useSelector(state => state.oidcUser.user);
  if (!isSignedIn(user)) return <LoginPage />;
  return <Element />;
}

export default function App() {
  const user = useSelector(state => state.oidcUser.user);
  const signedIn = isSignedIn(user);
  const event = useSelector(state => state.live.event);

  useEffect(() => {
    if (signedIn) startLive();
  }, [signedIn]);

  useEffect(() => {
    if (event) openEvent(event);
  }, [event]);

  return (
    <div style={{ height: '100%' }}>
      <ThemeProvider theme={theme}>
        <BusyIndicator />
        <NotificationDialog />
        <Header />
        <Routes>
          <Route path="/callback" element={<CallbackPage />} />
          <Route path="/login" element={<LoginPage />} />
          <Route path="/orginaizer" element={<PrivateRoute element={Orginaizer} />} />
          <Route path="/speaker" element={<PrivateRoute element={Speaker} />} />
          <Route path="/rav" element={<PrivateRoute element={Rav} />} />
          <Route path="/" element={<Navigate to="/login" replace />} />
        </Routes>
      </ThemeProvider>
    </div>
  );
}
