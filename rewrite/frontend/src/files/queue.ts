import { useSyncExternalStore } from "react";
import { cancelFileTransfer } from "@/api";

export type QueueTask = {
  id: number;
  label: string;
  status: "pending" | "running" | "done" | "failed";
  error?: string;
  run: () => Promise<void>;
};

type Snapshot = { tasks: QueueTask[]; paused: boolean; running: boolean };

/**
 * Serial transfer queue shared by the file workspace and the app header badge.
 * Ported from the Vue module-level refs; components subscribe through
 * useSyncExternalStore so a running task updates every consumer.
 */
class FileQueue {
  private state: Snapshot = { tasks: [], paused: false, running: false };
  private listeners = new Set<() => void>();
  private seq = 0;
  private draining = false;

  private emit() { this.state = { ...this.state, tasks: [...this.state.tasks] }; for (const listener of this.listeners) listener(); }

  subscribe = (listener: () => void) => { this.listeners.add(listener); return () => { this.listeners.delete(listener); }; };
  getSnapshot = () => this.state;

  enqueue(label: string, run: () => Promise<void>) {
    this.state.tasks = [...this.state.tasks, { id: ++this.seq, label, status: "pending", run }];
    this.emit();
    void this.drain();
  }

  private async drain() {
    if (this.draining || this.state.paused) return;
    this.draining = true;
    this.state.running = true;
    this.emit();
    try {
      while (!this.state.paused) {
        const task = this.state.tasks.find((item) => item.status === "pending");
        if (!task) break;
        task.status = "running";
        this.emit();
        try {
          await task.run();
          task.status = "done";
        } catch (error) {
          task.status = "failed";
          task.error = String(error);
        }
        this.emit();
      }
    } finally {
      this.draining = false;
      this.state.running = false;
      this.emit();
    }
  }

  pause() { this.state.paused = true; this.emit(); }
  resume() { this.state.paused = false; this.emit(); void this.drain(); }
  async cancelCurrent() { this.state.paused = true; this.emit(); await cancelFileTransfer().catch(() => undefined); }
  async cancelAll() {
    this.state.paused = true;
    this.emit();
    await cancelFileTransfer().catch(() => undefined);
    this.state.tasks = this.state.tasks.filter((task) => task.status === "running");
    this.emit();
  }
  clear() { this.state.tasks = this.state.tasks.filter((task) => task.status === "pending" || task.status === "running"); this.emit(); }
  retry(task: QueueTask) { task.status = "pending"; task.error = undefined; this.state.paused = false; this.emit(); void this.drain(); }
  remove(id: number) { this.state.tasks = this.state.tasks.filter((task) => task.id !== id || task.status === "running"); this.emit(); }
}

export const fileQueue = new FileQueue();

export function useFileQueue(): Snapshot {
  return useSyncExternalStore(fileQueue.subscribe, fileQueue.getSnapshot, fileQueue.getSnapshot);
}
