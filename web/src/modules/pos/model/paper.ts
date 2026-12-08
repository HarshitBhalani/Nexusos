import { useState } from 'react';

export type Paper = 't58' | 't80' | 'a4';

const PAPER_KEY = 'nx.pos.paper';
function readPaper(): Paper {
  const v = localStorage.getItem(PAPER_KEY);
  return v === 't58' || v === 'a4' ? v : 't80';
}

/** The receipt printer's paper width, remembered on this device. */
export function usePaper(): [Paper, (p: Paper) => void] {
  const [paper, setPaper] = useState<Paper>(readPaper);
  return [
    paper,
    (p) => {
      localStorage.setItem(PAPER_KEY, p);
      setPaper(p);
    },
  ];
}
