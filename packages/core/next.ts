import { getRedis } from "./index";

// Checks Redis Sorted Set `gonext:timers` for any sleeping workflows whose wake-up time has passed
export async function wakeDueTimers(): Promise<string[]> {
  const rdb = getRedis();
  const now = Date.now();

  const dueRunIds = await rdb.zrangebyscore("gonext:timers", "-inf", now);
  const woken: string[] = [];

  for (const runId of dueRunIds) {
    // Atomically remove from ZSET so concurrent workers never double-trigger the same run
    const removed = await rdb.zrem("gonext:timers", runId);
    if (removed === 0) continue;

    const targetUrl = await rdb.hget(`gonext:run:${runId}`, "_url");
    if (targetUrl) {
      fetch(targetUrl, {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          "x-gonext-run-id": runId,
        },
      }).catch(() => {});
      woken.push(runId);
    }
  }

  return woken;
}

// Drop `export const { GET, POST } = createNextHandler();` into `app/api/gonext/route.ts`
export function createNextHandler() {
  // Automatically start a 1-second background poller on long-running Node/Bun servers (Railway, VPS, Docker)
  const isServerless = Boolean(process.env.VERCEL || process.env.NETLIFY || process.env.AWS_LAMBDA_FUNCTION_NAME);
  if (!isServerless && !(globalThis as Record<string, unknown>).__GONEXT_POLLER_STARTED__) {
    (globalThis as Record<string, unknown>).__GONEXT_POLLER_STARTED__ = true;
    setInterval(() => {
      wakeDueTimers().catch(() => {});
    }, 1000);
  }

  return {
    async GET(req: Request): Promise<Response> {
      const url = new URL(req.url);
      const runId = url.searchParams.get("runId");

      // Inspect full step history & outputs for a run (`GET /api/gonext?runId=run_123`)
      if (runId) {
        const rdb = getRedis();
        const data = await rdb.hgetall(`gonext:run:${runId}`);
        if (!data || Object.keys(data).length === 0) {
          return Response.json({ error: "Run not found" }, { status: 404 });
        }
        return Response.json({ runId, state: data });
      }

      // Otherwise act as the timer wake-up tick endpoint
      const woken = await wakeDueTimers();
      return Response.json({ ok: true, wokenCount: woken.length, woken });
    },

    async POST(): Promise<Response> {
      const woken = await wakeDueTimers();
      return Response.json({ ok: true, wokenCount: woken.length, woken });
    },
  };
}
