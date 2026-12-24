import { createSlice } from '@reduxjs/toolkit';

const questionsSlice = createSlice({
  name: 'questions',
  initialState: [],
  reducers: {
    setQuestions:             (state, { payload }) => [...payload].reverse(),
    upsertQuestion:           (state, { payload: { question, keepTranslation } }) => {
      const i = state.findIndex(q => q._id === question._id);
      if (i < 0) { state.push(question); return; }
      const { he } = state[i].question.translation;
      state[i] = question;
      if (keepTranslation) state[i].question.translation.he = he;
    },
    removeQuestion:           (state, { payload }) => state.filter(q => q._id !== payload),
    editQuestionTranslation:  (state, { payload: { questionId, text } }) => {
      const q = state.find(q => q._id === questionId);
      if (q) q.question.translation.he = text;
    },
    markQuestionAsRead:       (state, { payload }) => {
      const q = state.find(q => q._id === payload);
      if (q) q.hasBeenRead = true;
    },
    discardQuestion:          (state, { payload }) => {
      const q = state.find(q => q._id === payload);
      if (q) q.discard = true;
    },
    approvedForBroadcast:     (state, { payload: { questionId, index } }) => {
      const q = state.find(q => q._id === questionId);
      if (q) { q.approvedForBroadcast = true; q.broadcastOrderingIndex = index; }
    },
    disapprovedForBroadcast:  (state, { payload }) => {
      const q = state.find(q => q._id === payload);
      if (q) { q.approvedForBroadcast = false; q.broadcastOrderingIndex = -1; }
    },
    hasBeenAsked:             (state, { payload }) => {
      const q = state.find(q => q._id === payload);
      if (q) q.hasBeenAsked = true;
    },
    broadcastOrder:           (state, { payload: { source, target } }) => {
      const sq = state.find(q => q._id === source.questionId);
      const tq = state.find(q => q._id === target.questionId);
      if (sq) sq.broadcastOrderingIndex = target.broadcastOrderingIndex;
      if (tq) tq.broadcastOrderingIndex = source.broadcastOrderingIndex;
    },
    clearAll:                 () => [],
  },
});

export const {
  setQuestions,
  upsertQuestion,
  removeQuestion,
  editQuestionTranslation,
  markQuestionAsRead,
  discardQuestion,
  approvedForBroadcast,
  disapprovedForBroadcast,
  hasBeenAsked,
  broadcastOrder,
  clearAll,
} = questionsSlice.actions;

export default questionsSlice.reducer;
