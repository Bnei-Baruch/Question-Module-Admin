import { api } from '../utils/data';
import {
  editQuestionTranslation,
  markQuestionAsRead as _markRead,
  discardQuestion as _discard,
  approvedForBroadcast as _approve,
  disapprovedForBroadcast as _disapprove,
  hasBeenAsked as _asked,
  broadcastOrder as _order,
  clearAll as _clearAllAction,
} from '../reducers/questions';

// Translations being typed or saved, by question id.
const edits = {};

export const isEditing = questionId => !!edits[questionId];

export const editQuestionTranslationAsync = (questionId, text) => dispatch => {
  dispatch(editQuestionTranslation({ questionId, text }));
  clearTimeout(edits[questionId]?.timer);
  edits[questionId] = { text, timer: setTimeout(() => saveTranslation(questionId), 300) };
};

// Repeats until the text is saved, e.g. after the connection is back.
const saveTranslation = async questionId => {
  const edit = edits[questionId];
  try {
    await api({
      type: 'questionAction',
      data: { action: 'editTranslation', questionId, text: edit.text },
      disableBI: true,
      disableErrorHandle: true,
    });
  } catch (err) {
    const status = err.response?.status;
    const retry = !status || status === 401 || status >= 500;
    if (retry) {
      if (edits[questionId] === edit) edit.timer = setTimeout(() => saveTranslation(questionId), 3000);
      return;
    }
  }
  if (edits[questionId] === edit) delete edits[questionId];
};

export const markQuestionAsRead = questionId => async (dispatch, getState) => {
  if (!getState().questions.find(q => q._id === questionId)?.hasBeenRead) {
    dispatch(_markRead(questionId));
    await api({ type: 'questionAction', data: { action: 'markQuestionAsRead', questionId } });
  }
};

export const discardQuestion = questionId => async dispatch => {
  dispatch(_discard(questionId));
  await api({ type: 'questionAction', data: { action: 'discardQuestion', questionId } });
};

export const disapprovedForBroadcast = questionId => async dispatch => {
  dispatch(_disapprove(questionId));
  await api({ type: 'questionAction', data: { action: 'disapprovedForBroadcast', questionId } });
};

export const approvedForBroadcast = questionId => async dispatch => {
  const index = new Date().getTime();
  dispatch(_approve({ questionId, index }));
  await api({ type: 'questionAction', data: { action: 'approvedForBroadcast', questionId, index } });
};

export const clearAll = () => async (dispatch, getState) => {
  dispatch(_clearAllAction());
  await api({ type: 'questionAction', data: { action: 'clearAll', event: getState().live.event } });
};

export const hasBeenAsked = questionId => async dispatch => {
  dispatch(_asked(questionId));
  await api({ type: 'questionAction', data: { action: 'hasBeenAsked', questionId } });
};

export const broadcastOrderDown = idx => async (dispatch, getState) => {
  const questions = getState().questions
    .slice().sort((a, b) => a.broadcastOrderingIndex - b.broadcastOrderingIndex)
    .filter(q => q.broadcastOrderingIndex > 0 && !q.clear && q.approvedForBroadcast && !q.discard);
  const source = { questionId: questions[idx]._id,     broadcastOrderingIndex: questions[idx].broadcastOrderingIndex };
  const target = { questionId: questions[idx + 1]._id, broadcastOrderingIndex: questions[idx + 1].broadcastOrderingIndex };
  dispatch(_order({ source, target }));
  await api({ type: 'questionAction', data: { action: 'broadcastOrder', target, source, questionId: source.questionId } });
};

export const broadcastOrderUp = idx => async (dispatch, getState) => {
  const questions = getState().questions
    .slice().sort((a, b) => a.broadcastOrderingIndex - b.broadcastOrderingIndex)
    .filter(q => q.broadcastOrderingIndex > 0 && !q.clear && q.approvedForBroadcast && !q.discard);
  const source = { questionId: questions[idx]._id,     broadcastOrderingIndex: questions[idx].broadcastOrderingIndex };
  const target = { questionId: questions[idx - 1]._id, broadcastOrderingIndex: questions[idx - 1].broadcastOrderingIndex };
  dispatch(_order({ source, target }));
  await api({ type: 'questionAction', data: { action: 'broadcastOrder', target, source, questionId: source.questionId } });
};
