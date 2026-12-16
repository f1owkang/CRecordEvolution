import { createContext } from 'preact';
import { useContext } from 'preact/hooks';

const LangCtx = createContext({
  lang: 'zh',
  t: function (k) {
    return k;
  },
});

const StyleCtx = createContext('md3');

function useTr() {
  return useContext(LangCtx);
}

function useStyle() {
  return useContext(StyleCtx);
}

export { LangCtx, useTr, StyleCtx, useStyle };
