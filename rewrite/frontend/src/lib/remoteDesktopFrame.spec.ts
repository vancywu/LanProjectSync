import { describe, expect, it } from "vitest";
import { copyRemoteDesktopPixels, readRemoteDesktopFrame } from "./remoteDesktopFrame";

function frameBuffer(width: number, height: number, stride: number, rows: number[][]): ArrayBuffer {
  const length = stride * height;
  const buffer = new ArrayBuffer(16 + length);
  const header = new DataView(buffer);
  header.setUint32(0, width, false);
  header.setUint32(4, height, false);
  header.setUint32(8, stride, false);
  header.setUint32(12, length, false);
  const bytes = new Uint8Array(buffer, 16);
  rows.flat().forEach((value, index) => { bytes[index] = value; });
  return buffer;
}

describe("remote desktop frame", () => {
  it("copies padded rows into a reusable pixel buffer", () => {
    const buffer = frameBuffer(2, 2, 12, [
      [1, 2, 3, 4, 5, 6, 7, 8, 90, 91, 92, 93],
      [11, 12, 13, 14, 15, 16, 17, 18, 94, 95, 96, 97],
    ]);
    const frame = readRemoteDesktopFrame(buffer);
    expect(frame).toEqual({ width: 2, height: 2, stride: 12, length: 24 });
    const pixels = new Uint8ClampedArray(16);
    expect(copyRemoteDesktopPixels(buffer, frame!, pixels)).toBe(true);
    expect([...pixels]).toEqual([1, 2, 3, 4, 5, 6, 7, 8, 11, 12, 13, 14, 15, 16, 17, 18]);
  });

  it("rejects malformed or oversized frames before allocating pixels", () => {
    expect(readRemoteDesktopFrame(new ArrayBuffer(8))).toBeNull();
    const invalidStride = frameBuffer(2, 1, 4, [[1, 2, 3, 4]]);
    expect(readRemoteDesktopFrame(invalidStride)).toBeNull();

    const oversized = new ArrayBuffer(16);
    const header = new DataView(oversized);
    header.setUint32(0, 32768, false);
    header.setUint32(4, 32768, false);
    header.setUint32(8, 32768 * 4, false);
    header.setUint32(12, 0, false);
    expect(readRemoteDesktopFrame(oversized)).toBeNull();
  });
});
