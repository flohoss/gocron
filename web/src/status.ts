export const Status = {
  Running: 1,
  Stopped: 2,
  Finished: 3,
  Canceled: 4,
} as const;

export type Status = (typeof Status)[keyof typeof Status];
