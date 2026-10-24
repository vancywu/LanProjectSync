import { ref } from "vue";

export type QueueTask = {
  id: number;
  label: string;
  status: "pending" | "running" | "done" | "failed";
  error?: string;
  run: () => Promise<void>;
};

export const localQueue = ref<QueueTask[]>([]);
export const localQueuePaused = ref(false);
export const localQueueRunning = ref(false);

type Controls = {
  pause: () => void;
  resume: () => void;
  cancelCurrent: () => void;
  cancelAll: () => void;
  retry: (task: QueueTask) => void;
  clear: () => void;
};

let controls: Controls | null = null;

export function bindQueueControls(value: Controls) {
  controls = value;
}
export function pauseLocalQueue() {
  controls?.pause();
}
export function resumeLocalQueue() {
  controls?.resume();
}
export function cancelLocalCurrent() {
  controls?.cancelCurrent();
}
export function cancelLocalAll() {
  controls?.cancelAll();
}
export function retryLocalTask(task: QueueTask) {
  controls?.retry(task);
}
export function clearLocalQueue() {
  controls?.clear();
}
