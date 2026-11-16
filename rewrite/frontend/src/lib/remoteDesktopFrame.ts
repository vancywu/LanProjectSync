export type RemoteDesktopFrame = {
  width: number;
  height: number;
  stride: number;
  length: number;
};

const HEADER_BYTES = 16;
const MAX_FRAME_BYTES = 128 * 1024 * 1024;

export function readRemoteDesktopFrame(buffer: ArrayBuffer): RemoteDesktopFrame | null {
  if (buffer.byteLength < HEADER_BYTES) return null;
  const view = new DataView(buffer);
  const width = view.getUint32(0, false);
  const height = view.getUint32(4, false);
  const stride = view.getUint32(8, false);
  const length = view.getUint32(12, false);
  const rowBytes = width * 4;
  const pixelBytes = rowBytes * height;
  if (!width || !height || width > 32768 || height > 32768 || stride < rowBytes) return null;
  if (!Number.isSafeInteger(pixelBytes) || pixelBytes > MAX_FRAME_BYTES) return null;
  if (length > buffer.byteLength - HEADER_BYTES || stride * height > length) return null;
  return { width, height, stride, length };
}

export function copyRemoteDesktopPixels(
  buffer: ArrayBuffer,
  frame: RemoteDesktopFrame,
  target: Uint8ClampedArray,
): boolean {
  const rowBytes = frame.width * 4;
  const pixelBytes = rowBytes * frame.height;
  if (target.byteLength < pixelBytes || frame.length > buffer.byteLength - HEADER_BYTES || frame.stride < rowBytes || frame.stride * frame.height > frame.length) return false;

  const source = new Uint8Array(buffer, HEADER_BYTES, frame.length);
  if (frame.stride === rowBytes) {
    target.set(source.subarray(0, pixelBytes));
    return true;
  }
  for (let row = 0; row < frame.height; row += 1) {
    const start = row * frame.stride;
    target.set(source.subarray(start, start + rowBytes), row * rowBytes);
  }
  return true;
}
