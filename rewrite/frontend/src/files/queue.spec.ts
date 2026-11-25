import { beforeEach, describe, expect, it, vi } from "vitest";

const { cancelFileTransferMock } = vi.hoisted(() => ({
  cancelFileTransferMock: vi.fn(async () => {}),
}));

vi.mock("@/api", () => ({
  cancelFileTransfer: cancelFileTransferMock,
}));

import { fileQueue } from "./queue";

describe("FileQueue", () => {
  beforeEach(async () => {
    cancelFileTransferMock.mockClear();
    await fileQueue.cancelAll();
    fileQueue.clear();
  });

  it("resets paused after cancelAll so subsequent enqueued tasks run", async () => {
    let releaseRunning!: () => void;
    const runningStarted = new Promise<void>((resolve) => {
      fileQueue.enqueue("task-1", () => new Promise<void>((done) => {
        releaseRunning = done;
        resolve();
      }));
    });
    await runningStarted;
    fileQueue.enqueue("task-2", async () => {});

    const cancelling = fileQueue.cancelAll();
    releaseRunning();
    await cancelling;

    expect(fileQueue.getSnapshot().paused).toBe(false);
    expect(cancelFileTransferMock).toHaveBeenCalledTimes(1);

    const ran = vi.fn(async () => {});
    fileQueue.enqueue("task-3", ran);
    await vi.waitFor(() => {
      const task3 = fileQueue.getSnapshot().tasks.find((task) => task.label === "task-3");
      expect(task3?.status).toBe("done");
    });
    expect(ran).toHaveBeenCalledTimes(1);
  });

  it("keeps explicit pause active when new tasks are enqueued", async () => {
    fileQueue.pause();
    const ran = vi.fn(async () => {});
    fileQueue.enqueue("paused-task", ran);
    await Promise.resolve();

    expect(fileQueue.getSnapshot().paused).toBe(true);
    expect(ran).not.toHaveBeenCalled();

    fileQueue.resume();
    await vi.waitFor(() => {
      const task = fileQueue.getSnapshot().tasks.find((item) => item.label === "paused-task");
      expect(task?.status).toBe("done");
    });
    expect(ran).toHaveBeenCalledTimes(1);
  });
});
