import { beforeEach, describe, expect, it, vi } from "vitest";
import {
  bindQueueControls,
  cancelLocalAll,
  cancelLocalCurrent,
  clearLocalQueue,
  localQueue,
  localQueuePaused,
  localQueueRunning,
  pauseLocalQueue,
  resumeLocalQueue,
  retryLocalTask,
  useTransferQueueController,
  type QueueTask,
} from "./useTransferQueue";

function controls() {
  return {
    pause: vi.fn(),
    resume: vi.fn(),
    cancelCurrent: vi.fn(),
    cancelAll: vi.fn(),
    retry: vi.fn(),
    clear: vi.fn(),
  };
}

describe("useTransferQueue", () => {
  beforeEach(() => {
    localQueue.value = [];
    localQueuePaused.value = false;
    localQueueRunning.value = false;
  });

  it("暴露可写的队列状态", () => {
    expect(localQueue.value).toEqual([]);
    const task: QueueTask = { id: 1, label: "上传", status: "pending", run: async () => {} };
    localQueue.value = [task];
    localQueuePaused.value = true;
    localQueueRunning.value = true;
    expect(localQueue.value).toHaveLength(1);
    expect(localQueuePaused.value).toBe(true);
    expect(localQueueRunning.value).toBe(true);
  });

  it("绑定后每个操作都转到实现上", () => {
    const c = controls();
    bindQueueControls(c);
    pauseLocalQueue();
    resumeLocalQueue();
    cancelLocalCurrent();
    cancelLocalAll();
    clearLocalQueue();
    expect(c.pause).toHaveBeenCalledOnce();
    expect(c.resume).toHaveBeenCalledOnce();
    expect(c.cancelCurrent).toHaveBeenCalledOnce();
    expect(c.cancelAll).toHaveBeenCalledOnce();
    expect(c.clear).toHaveBeenCalledOnce();
  });

  it("重试把任务原样传回去", () => {
    const c = controls();
    bindQueueControls(c);
    const task: QueueTask = { id: 7, label: "下载", status: "failed", run: async () => {} };
    retryLocalTask(task);
    expect(c.retry).toHaveBeenCalledWith(task);
  });

  it("重新绑定后只调用最新实现", () => {
    const first = controls();
    const second = controls();
    bindQueueControls(first);
    bindQueueControls(second);
    pauseLocalQueue();
    expect(first.pause).not.toHaveBeenCalled();
    expect(second.pause).toHaveBeenCalledOnce();
  });
});

describe("useTransferQueueController", () => {
  beforeEach(() => {
    localQueue.value = [];
    localQueuePaused.value = false;
    localQueueRunning.value = false;
  });

  it("按入队顺序串行执行", async () => {
    const order: string[] = [];
    const c = useTransferQueueController();
    c.enqueue("a", async () => {
      order.push("a");
    });
    c.enqueue("b", async () => {
      order.push("b");
    });
    await vi.waitFor(() => expect(localQueueRunning.value).toBe(false));
    expect(order).toEqual(["a", "b"]);
    expect(localQueue.value.map((task) => task.status)).toEqual(["done", "done"]);
    expect(c.transferring.value).toBe(false);
  });

  it("失败的任务记下错误，后面的任务照常执行", async () => {
    const c = useTransferQueueController();
    c.enqueue("坏任务", async () => {
      throw new Error("磁盘满了");
    });
    c.enqueue("好任务", async () => {});
    await vi.waitFor(() => expect(localQueueRunning.value).toBe(false));
    expect(localQueue.value[0].status).toBe("failed");
    expect(localQueue.value[0].error).toContain("磁盘满了");
    expect(localQueue.value[1].status).toBe("done");
  });

  it("暂停时任务留在队列里，继续后才跑", async () => {
    const c = useTransferQueueController();
    c.pause();
    const run = vi.fn(async () => {});
    c.enqueue("待传", run);
    await Promise.resolve();
    expect(run).not.toHaveBeenCalled();
    expect(localQueue.value[0].status).toBe("pending");
    c.resume();
    await vi.waitFor(() => expect(localQueue.value[0].status).toBe("done"));
  });

  it("清理只保留未完成的任务", () => {
    const c = useTransferQueueController();
    localQueue.value = [
      { id: 1, label: "完成", status: "done", run: async () => {} },
      { id: 2, label: "失败", status: "failed", run: async () => {} },
      { id: 3, label: "排队", status: "pending", run: async () => {} },
      { id: 4, label: "进行", status: "running", run: async () => {} },
    ];
    c.clear();
    expect(localQueue.value.map((task) => task.label)).toEqual(["排队", "进行"]);
  });

  it("重试把失败任务重新排队并清掉错误", async () => {
    const c = useTransferQueueController();
    let attempt = 0;
    c.enqueue("重试我", async () => {
      attempt += 1;
      if (attempt === 1) throw new Error("第一次失败");
    });
    await vi.waitFor(() => expect(localQueueRunning.value).toBe(false));
    const task = localQueue.value[0];
    expect(task.status).toBe("failed");
    c.retry(task);
    await vi.waitFor(() => expect(localQueue.value[0].status).toBe("done"));
    expect(task.error).toBeUndefined();
    expect(attempt).toBe(2);
  });

  it("取消全部会暂停、调用取消接口并丢掉排队任务", async () => {
    const cancel = vi.fn(async () => undefined);
    const c = useTransferQueueController({ cancel });
    localQueue.value = [
      { id: 1, label: "进行", status: "running", run: async () => {} },
      { id: 2, label: "排队", status: "pending", run: async () => {} },
    ];
    await c.cancelAll();
    expect(cancel).toHaveBeenCalledOnce();
    expect(localQueuePaused.value).toBe(true);
    expect(localQueue.value.map((task) => task.label)).toEqual(["进行"]);
  });

  it("取消当前只暂停并请求取消，不动队列", async () => {
    const cancel = vi.fn(async () => undefined);
    const c = useTransferQueueController({ cancel });
    localQueue.value = [{ id: 1, label: "进行", status: "running", run: async () => {} }];
    await c.cancelCurrent();
    expect(cancel).toHaveBeenCalledOnce();
    expect(localQueuePaused.value).toBe(true);
    expect(localQueue.value).toHaveLength(1);
  });

  it("跑完一批后触发刷新回调", async () => {
    const refresh = vi.fn(async () => {});
    const c = useTransferQueueController({ refresh });
    c.enqueue("任务", async () => {});
    await vi.waitFor(() => expect(refresh).toHaveBeenCalledOnce());
  });
});
