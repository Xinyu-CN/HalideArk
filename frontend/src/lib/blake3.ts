import { createBLAKE3 } from "hash-wasm";

const CHUNK_SIZE = 4 * 1024 * 1024;

/**
 * Computes the BLAKE3 hex digest of a file in 4 MiB chunks so that large
 * media files never need to be fully resident in memory.
 */
export async function hashFileBlake3(
  file: File,
  onProgress?: (hashed: number, total: number) => void,
): Promise<string> {
  const hasher = await createBLAKE3();
  hasher.init();
  let offset = 0;
  while (offset < file.size) {
    const end = Math.min(offset + CHUNK_SIZE, file.size);
    const buffer = await file.slice(offset, end).arrayBuffer();
    hasher.update(new Uint8Array(buffer));
    offset = end;
    onProgress?.(offset, file.size);
  }
  return hasher.digest("hex");
}
