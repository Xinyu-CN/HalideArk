import { createBLAKE3 } from "hash-wasm";

const CHUNK_SIZE = 4 * 1024 * 1024;

type HasherInstance = Awaited<ReturnType<typeof createBLAKE3>>;

let cachedHasherPromise: Promise<HasherInstance> | null = null;

function getHasher(): Promise<HasherInstance> {
  if (!cachedHasherPromise) {
    cachedHasherPromise = createBLAKE3();
  }
  return cachedHasherPromise;
}

interface WorkerRequest {
  id: number;
  file: File;
}

let queueChain: Promise<void> = Promise.resolve();

self.onmessage = (event: MessageEvent<WorkerRequest>) => {
  const { id, file } = event.data;
  queueChain = queueChain.then(async () => {
    try {
      const hasher = await getHasher();
      hasher.init();
      let offset = 0;
      let lastPct = -1;
      while (offset < file.size) {
        const end = Math.min(offset + CHUNK_SIZE, file.size);
        const buffer = await file.slice(offset, end).arrayBuffer();
        hasher.update(new Uint8Array(buffer));
        offset = end;
        const pct = file.size > 0 ? Math.round((offset / file.size) * 100) : 100;
        if (pct !== lastPct) {
          lastPct = pct;
          self.postMessage({ id, type: "progress", hashed: offset, total: file.size });
        }
      }
      const digest = hasher.digest("hex");
      self.postMessage({ id, type: "done", digest });
    } catch (err) {
      const message = err instanceof Error ? err.message : "BLAKE3 worker error";
      self.postMessage({ id, type: "error", message });
    }
  });
};
