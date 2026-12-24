import { createSlice } from '@reduxjs/toolkit';

const EVENT_KEY = 'qst.event';

const liveSlice = createSlice({
  name: 'live',
  initialState: { events: [], event: null, connected: false },
  reducers: {
    setEvents: (state, { payload }) => {
      const saved = localStorage.getItem(EVENT_KEY);
      state.events = payload;
      state.event = payload.includes(saved) ? saved : payload[0];
    },
    setEvent: (state, { payload }) => {
      localStorage.setItem(EVENT_KEY, payload);
      state.event = payload;
    },
    setConnected: (state, { payload }) => { state.connected = payload; },
  },
});

export const { setEvents, setEvent, setConnected } = liveSlice.actions;
export default liveSlice.reducer;
