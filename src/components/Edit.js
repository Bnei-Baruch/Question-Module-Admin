import React from 'react';
import InputBase from '@mui/material/InputBase';
import { useSelector, useDispatch } from 'react-redux';
import { editQuestionTranslationAsync } from 'actions/questions';

// Plain text on purpose: questions come from users and must never be rendered as HTML.
export default function Edit({ questionId }) {
  const dispatch = useDispatch();
  const text = useSelector(state =>
    state.questions.find(q => q._id === questionId)?.question?.translation?.he || '');

  return (
    <InputBase
      multiline
      fullWidth
      value={text}
      onChange={e => dispatch(editQuestionTranslationAsync(questionId, e.target.value))}
      inputProps={{ dir: 'rtl' }}
      sx={{ p: 0, font: 'inherit', color: 'inherit' }}
    />
  );
}
