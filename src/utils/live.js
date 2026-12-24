import { api, getHeaders } from 'utils/data';
import { store } from 'store/configureStore';
import { setQuestions, upsertQuestion, removeQuestion } from 'reducers/questions';
import { setEvents, setConnected } from 'reducers/live';
import { isEditing } from 'actions/questions';

const RETRY = 3000;
const SILENCE = 25000; // the server sends something at least every 10 seconds

let started = false;
let current = null; // AbortController of the open stream

const showList = questions => {
  // Keep the texts that are being typed or not saved yet.
  const local = store.getState().questions.filter(q => isEditing(q._id));
  store.dispatch(setQuestions(questions.map(q => {
    const mine = local.find(l => l._id === q._id);
    return mine ? { ...q, question: mine.question } : q;
  })));
};

const apply = ({ questions, question, removed }) => {
  if (questions) showList(questions);
  else if (removed) store.dispatch(removeQuestion(removed));
  else if (question) store.dispatch(upsertQuestion({ question, keepTranslation: isEditing(question._id) }));
};

// Reads the stream until it breaks: first the whole list, then changes, a line of JSON each.
const read = async (event, stream) => {
  let timer;
  const alive = () => {
    clearTimeout(timer);
    timer = setTimeout(() => stream.abort(), SILENCE);
  };
  try {
    alive();
    const res = await fetch(`/api/live?event=${encodeURIComponent(event)}`, {
      headers: getHeaders(),
      signal: stream.signal,
    });
    if (!res.ok) throw new Error(`live: ${res.status}`);
    const reader = res.body.pipeThrough(new TextDecoderStream()).getReader();
    let rest = '';
    for (;;) {
      const { value, done } = await reader.read();
      if (done || stream !== current) return;
      alive();
      const lines = (rest + value).split('\n');
      rest = lines.pop();
      lines.filter(Boolean).forEach(line => apply(JSON.parse(line)));
      store.dispatch(setConnected(true));
    }
  } finally {
    clearTimeout(timer);
    stream.abort();
  }
};

// Shows the event and follows it, reconnecting until another one is opened.
export const openEvent = async event => {
  current?.abort();
  current = null;
  store.dispatch(setQuestions([]));
  store.dispatch(setConnected(false));
  let stream;
  do {
    stream = current = new AbortController();
    try {
      await read(event, stream);
    } catch (err) {
      if (stream === current) console.error('live stream', err);
    }
    if (stream !== current) return;
    store.dispatch(setConnected(false));
    await new Promise(resolve => setTimeout(resolve, RETRY));
  } while (stream === current);
};

window.addEventListener('offline', () => current?.abort());

export const startLive = async (quiet = false) => {
  if (started) return;
  started = true;
  try {
    const { events } = await api({ type: 'config', disableErrorHandle: quiet });
    store.dispatch(setEvents(events));
  } catch (err) {
    started = false;
    setTimeout(() => startLive(true), RETRY);
  }
};
