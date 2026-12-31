import { createBLAKE3 } from "hash-wasm";

const CHUNK_SIZE = 4 * 1024 * 1024;

type HasherInstance = Awaited<ReturnType<typeof createBLAKE3>>;

let singletonHasherPromise: Promise<HasherInstance> | null = null;
let fallbackQueue: Promise<void> = Promise.resolve();

function getSingletonHasher(): Promise<HasherInstance> {
  if (!singletonHasherPromise) {
    singletonHasherPromise = createBLAKE3();
  }
  return singletonHasherPromise;
}

interface PendingJob {
  resolve: (digest: string) => void;
  reject: (err: Error) => void;
  onProgress?: (hashed: number, total: number) => void;
}

let sharedWorker: Worker | null = null;
let workerDisabled = false;
let nextJobId = 1;
const pendingJobs = new Map<number, PendingJob>();

function getBlake3Worker(): Worker | null {
  if (workerDisabled || typeof window === "undefined" || typeof Worker === "undefined") {
    return null;
  }
  if (sharedWorker) return sharedWorker;
  try {
    const worker = new Worker(new URL("./blake3.worker.ts", import.meta.url));
    worker.onmessage = (
      ev: MessageEvent<
        | { id: number; type: "progress"; hashed: number; total: number }
        | { id: number; type: "done"; digest: string }
        | { id: number; type: "error"; message: string }
      >,
    ) => {
      const msg = ev.data;
      const job = pendingJobs.get(msg.id);
      if (!job) return;
      if (msg.type === "progress") {
        job.onProgress?.(msg.hashed, msg.total);
      } else if (msg.type === "done") {
        pendingJobs.delete(msg.id);
        job.resolve(msg.digest);
      } else if (msg.type === "error") {
        pendingJobs.delete(msg.id);
        job.reject(new Error(msg.message));
      }
    };
    worker.onerror = () => {
      workerDisabled = true;
      sharedWorker = null;
      for (const [id, job] of pendingJobs.entries()) {
        pendingJobs.delete(id);
        job.reject(new Error("BLAKE3 worker unavailable"));
      }
    };
    sharedWorker = worker;
    return worker;
  } catch {
    workerDisabled = true;
    return null;
  }
}

async function hashOnMainThread(
  file: File,
  onProgress?: (hashed: number, total: number) => void,
): Promise<string> {
  let result = "";
  const run = fallbackQueue.then(async () => {
    const hasher = await getSingletonHasher();
    hasher.init();
    let offset = 0;
    while (offset < file.size) {
      const end = Math.min(offset + CHUNK_SIZE, file.size);
      const buffer = await file.slice(offset, end).arrayBuffer();
      hasher.update(new Uint8Array(buffer));
      offset = end;
      onProgress?.(offset, file.size);
    }
    result = hasher.digest("hex");
  });
  fallbackQueue = run.catch(() => {});
  await run;
  return result;
}

/**
 * Computes the BLAKE3 hex digest of a file in 4 MiB chunks inside a dedicated
 * Web Worker (falling back to a cached singleton WASM instance on the main thread).
 */
export async function hashFileBlake3(
  file: File,
  onProgress?: (hashed: number, total: number) => void,
): Promise<string> {
  const worker = getBlake3Worker();
  if (worker) {
    try {
      return await new Promise<string>((resolve, reject) => {
        const id = nextJobId++;
        pendingJobs.set(id, { resolve, reject, onProgress });
        worker.postMessage({ id, file });
      });
    } catch {
      // fall through to cached main-thread WASM instance
    }
  }
  return hashOnMainThread(file, onProgress);
}
