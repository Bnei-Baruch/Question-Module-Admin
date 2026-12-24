import axios from 'axios';
import { incrementBusyIndicator, decrementBusyIndicator } from '../actions/busyIndicator';
// import { getStoredCredentials, saveCredentials, clearCredentials } from './auth';
import { showNotification } from '../actions/notification';
export let dispatch, getState;

const urlPrefix = '';

const apiMap = {
    config: {
        url: '/api/config',
        method: 'get'
    },
    getQuestions: {
        url: '/api/getQuestions',
        method: 'post'
    },
    questionAction: {
        url: '/api/questionAction',
        method: 'post'
    }
}

export const getHeaders = () => {
    const token = getState().oidcUser.user?.access_token;
    return token ? { Authorization: `Bearer ${token}` } : {};
}

export function api(cfg) {
    !cfg.disableBI && dispatch(incrementBusyIndicator());
    return new Promise((resolve, reject) => {
        axios({
            url: urlPrefix + apiMap[cfg.type].url,
            data: cfg.data,
            method: apiMap[cfg.type].method.toLowerCase(),
            headers: !cfg.dontSendHeaders && getHeaders()
        }).then(res => {
            !cfg.disableBI && dispatch(decrementBusyIndicator());
            resolve(res.data);
        }, err => {
            !cfg.disableBI && dispatch(decrementBusyIndicator());
            console.log("data api error: ", err.response);

            !cfg.disableErrorHandle && dispatch(showNotification({
                title: 'Error',
                text: err.response?.data?.msg || 'No connection to the server',
            }));
            reject(err);
        });
});
}

export function setDispatch(d) {
    dispatch = d;
}

export function setGetState(g) {
    getState = g;
}