import mqtt from 'mqtt';
import { api } from 'utils/data';
import { store } from 'store/configureStore';
import { setQuestions, upsertQuestion, removeQuestion } from 'reducers/questions';
import { setEvents, setConnected } from 'reducers/live';
import { isEditing } from 'actions/questions';

// Every question is a retained message in <topicPrefix>/<event>/<id>, an empty one means it was
// deleted. The admin only reads them, all the changes go through the API.
const RETRY = 3000;

let client;
let config;
let subscription = null; // topic filter of the current event
let queue = null;        // messages received while the list is loading

const apply = ({ id, question }) => {
  if (!question) {
    store.dispatch(removeQuestion(id));
    return;
  }
  // Do not replace the text the operator is typing right now.
  store.dispatch(upsertQuestion({ question, keepTranslation: isEditing(id) }));
};

const onMessage = (topic, payload) => {
  const [event, id] = topic.slice(config.topicPrefix.length + 1).split('/');
  if (event !== store.getState().live.event) return;
  let question = null;
  try {
    if (payload.length) question = JSON.parse(payload.toString());
  } catch (err) {
    console.error('bad question message', topic, err);
    return;
  }
  queue ? queue.push({ id, question }) : apply({ id, question });
};

// The list always comes from the API: MQTT says nothing about questions deleted while we were
// offline. Messages that come during the request are applied on top of it.
const load = async (quiet = false) => {
  const mine = queue = [];
  const { event } = store.getState().live;
  let questions;
  try {
    questions = await api({ type: 'getQuestions', data: { event }, disableErrorHandle: quiet });
  } catch (err) {
    setTimeout(() => queue === mine && load(true), RETRY);
    return;
  }
  if (queue !== mine) return; // a newer load has started
  queue = null;
  const texts = store.getState().questions.filter(q => isEditing(q._id));
  store.dispatch(setQuestions(questions.map(q => {
    const local = texts.find(t => t._id === q._id);
    return local ? { ...q, question: local.question } : q;
  })));
  mine.forEach(apply);
};

const subscribe = () => {
  const topic = `${config.topicPrefix}/${store.getState().live.event}/+`;
  if (subscription && subscription !== topic) client.unsubscribe(subscription);
  subscription = topic;
  client.subscribe(topic, { qos: 1 }, (err, granted) => {
    const ok = !err && granted.every(g => g.qos < 128);
    if (!ok) console.error('subscribe is refused', topic, err);
    store.dispatch(setConnected(ok));
  });
};

const token = () => store.getState().oidcUser.user?.access_token;

const connect = () => {
  const { profile } = store.getState().oidcUser.user;
  client = mqtt.connect(config.mqttUrl, {
    protocolVersion: 5,
    clientId: `qst-admin-${profile.sub}-${Math.random().toString(36).slice(2, 8)}`,
    username: profile.email || profile.preferred_username || profile.sub,
    password: token(),
    clean: true,
    resubscribe: false,
    keepalive: 10,
    reconnectPeriod: 2000,
    // called before every connect: the token may have been renewed
    transformWsUrl: (url, options, c) => {
      c.options.password = token();
      return url;
    },
  });
  client.on('connect', () => { subscribe(); load(); });
  client.on('close', () => store.dispatch(setConnected(false)));
  client.on('error', err => console.error('mqtt error', err));
  client.on('message', onMessage);
};

export const startLive = async (quiet = false) => {
  if (config) return;
  try {
    config = await api({ type: 'config', disableErrorHandle: quiet });
  } catch (err) {
    setTimeout(() => startLive(true), RETRY);
    return;
  }
  store.dispatch(setEvents(config.events));
};

// Shows the current event: called when it is known and every time it is changed.
export const openEvent = () => {
  store.dispatch(setQuestions([]));
  load();
  if (!config.mqttUrl) return;
  if (!client) connect();
  else if (client.connected) subscribe();
};
