import React from 'react';
import { createRoot } from 'react-dom/client';
import { store } from './store/configureStore';
import Root from './containers/Root';
import { setDispatch, setGetState } from './utils/data';

setDispatch(store.dispatch);
setGetState(store.getState);

createRoot(document.getElementById('root')).render(<Root />);
