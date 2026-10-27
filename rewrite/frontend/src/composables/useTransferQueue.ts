import { ref } from "vue";
import { cancelFileTransfer } from "../api";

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

/**
 * 队列控制器：串行执行排队中的任务，提供暂停、继续、取消、清理与重试。
 *
 * 队列状态本身是模块级 ref（App 的角标和传输弹窗都要读），这里只把"怎么跑"
 * 从 FilesPage 里拿出来，让页面专心处理文件操作。刷新回调在跑完之后触发，
 * 避免传输结束面板还停在旧目录。
 */
export function useTransferQueueController(options: {
  refresh?: () => void | Promise<void>;
  cancel?: () => Promise<unknown>;
} = {}) {
  const transferring = ref(false);
  let seq = 0;
  const cancel = options.cancel ?? (() => cancelFileTransfer());

  async function drain() {
    if (localQueueRunning.value || localQueuePaused.value) return;
    localQueueRunning.value = true;
    transferring.value = true;
    try {
      while (!localQueuePaused.value) {
        const task = localQueue.value.find((item) => item.status === "pending");
        if (!task) break;
        task.status = "running";
        try {
          await task.run();
          task.status = "done";
        } catch (e) {
          task.status = "failed";
          task.error = String(e);
        }
      }
    } finally {
      localQueueRunning.value = false;
      transferring.value = false;
      await options.refresh?.();
    }
  }

  function enqueue(label: string, run: () => Promise<void>) {
    localQueue.value.push({ id: ++seq, label, status: "pending", run });
    void drain();
  }

  function pause() {
    localQueuePaused.value = true;
  }
  function resume() {
    localQueuePaused.value = false;
    void drain();
  }
  async function cancelCurrent() {
    localQueuePaused.value = true;
    await cancel();
  }
  async function cancelAll() {
    localQueuePaused.value = true;
    await cancel().catch(() => undefined);
    localQueue.value = localQueue.value.filter((task) => task.status === "running");
  }
  function clear() {
    localQueue.value = localQueue.value.filter(
      (task) => task.status === "pending" || task.status === "running",
    );
  }
  function retry(task: QueueTask) {
    task.status = "pending";
    task.error = undefined;
    localQueuePaused.value = false;
    void drain();
  }

  return { transferring, enqueue, drain, pause, resume, cancelCurrent, cancelAll, clear, retry };
}
