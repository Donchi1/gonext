import Redis from "ioredis";

export interface GoNextConfig {
  redisUrl?: string;
  apiKey?: string;
  cloudUrl?: string;
}

export interface StepOptions {
  retries?: number;
}

export interface StepContext {
  run<T>(stepId: string, fn: () => Promise<T> | T, options?: StepOptions): Promise<T>;
  sleep(stepId: string, seconds: number): Promise<void>;
}

// Thrown when `step.sleep()` suspends a workflow so the worker exits at $0 cost
export class WorkflowSleepingError extends Error {
  constructor(public runId: string, public wakeAtMs: number) {
    super(`Workflow ${runId} sleeping until ${wakeAtMs}`);
    this.name = "WorkflowSleepingError";
  }
}

// Thrown in standalone serverless mode after each step so the next step runs in a fresh HTTP call
export class StepYieldError extends Error {
  constructor(public runId: string, public completedStepId: string) {
    super(`Step ${completedStepId} yielded for run ${runId}`);
    this.name = "StepYieldError";
  }
}

let config: GoNextConfig = {
  redisUrl: process.env.GONEXT_REDIS_URL || process.env.REDIS_URL,
  apiKey: process.env.GONEXT_API_KEY,
  cloudUrl: process.env.GONEXT_CLOUD_URL || "https://gonext.run",
};

let sharedRedis: Redis | null = null;

// Optional explicit configuration for custom Redis URLs or goNext Cloud API keys
export function configureGoNext(userConfig: GoNextConfig): void {
  config = { ...config, ...userConfig };
  if (userConfig.redisUrl && sharedRedis) {
    sharedRedis.disconnect();
    sharedRedis = null;
  }
}

export function getRedis(): Redis {
  if (!sharedRedis) {
    sharedRedis = new Redis(config.redisUrl || "redis://localhost:6379", {
      maxRetriesPerRequest: 3,
    });
  }
  return sharedRedis;
}

// Streams step status to goNext Cloud Dashboard when optional `apiKey` is provided
function emitCloudTelemetry(payload: Record<string, unknown>): void {
  if (!config.apiKey) return;
  fetch(`${config.cloudUrl}/v1/telemetry`, {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      Authorization: `Bearer ${config.apiKey}`,
    },
    body: JSON.stringify(payload),
  }).catch(() => {});
}

// Registers sleep timers with goNext's 100ms cloud scheduler when `apiKey` is provided
function registerCloudTimer(runId: string, wakeAtMs: number, callbackUrl?: string): void {
  if (!config.apiKey || !callbackUrl) return;
  fetch(`${config.cloudUrl}/v1/timers`, {
    method: "POST",
    headers: {
      "Content-Type": "application/json",
      Authorization: `Bearer ${config.apiKey}`,
    },
    body: JSON.stringify({ runId, wakeAtMs, callbackUrl }),
  }).catch(() => {});
}

export function createStep(
  runId: string,
  options?: { yieldAfterStep?: boolean; callbackUrl?: string }
): StepContext {
  // 1. Accelerated Mode: Delegate directly to Go/Firecracker host when running under `goNext`
  const nativeBridge = (globalThis as Record<string, unknown>).__GONEXT_STEP__ as StepContext | undefined;
  if (nativeBridge) {
    return nativeBridge;
  }

  // 2. Standalone Mode: Runs on any Next.js/Node.js project using the developer's Redis
  const rdb = getRedis();
  const stateKey = `gonext:run:${runId}`;

  return {
    async run<T>(stepId: string, fn: () => Promise<T> | T, stepOpts?: StepOptions): Promise<T> {
      // Return cached output immediately if this step already completed
      const cached = await rdb.hget(stateKey, `step:${stepId}`);
      if (cached !== null) {
        const parsed = JSON.parse(cached);
        return parsed.output as T;
      }

      const maxRetries = stepOpts?.retries ?? 3;
      const start = Date.now();
      let lastErr: unknown;

      for (let attempt = 0; attempt <= maxRetries; attempt++) {
        try {
          const output = await fn();
          const durationMs = Date.now() - start;
          const record = {
            stepId,
            status: "COMPLETED",
            output: output ?? null,
            durationMs,
            updatedAt: new Date().toISOString(),
          };

          await rdb
            .multi()
            .hset(stateKey, `step:${stepId}`, JSON.stringify(record))
            .hset(stateKey, "_status", "RUNNING")
            .expire(stateKey, 60 * 60 * 24 * 7)
            .exec();

          emitCloudTelemetry({ runId, ...record });

          // Chain into a fresh HTTP request on serverless platforms so 1-hour jobs never time out
          if (options?.yieldAfterStep) {
            throw new StepYieldError(runId, stepId);
          }

          return output;
        } catch (err) {
          if (err instanceof StepYieldError) throw err;
          lastErr = err;
          if (attempt < maxRetries) {
            await new Promise((r) => setTimeout(r, 200 * Math.pow(2, attempt)));
          }
        }
      }

      const errMsg = lastErr instanceof Error ? lastErr.message : String(lastErr);
      await rdb.hset(
        stateKey,
        `step:${stepId}`,
        JSON.stringify({ stepId, status: "FAILED", error: errMsg, updatedAt: new Date().toISOString() })
      );
      emitCloudTelemetry({ runId, stepId, status: "FAILED", error: errMsg });
      throw lastErr;
    },

    async sleep(stepId: string, seconds: number): Promise<void> {
      const sleepField = `sleep:${stepId}`;
      const status = await rdb.hget(stateKey, sleepField);

      if (status === "DONE") return;

      if (status) {
        const wakeAtMs = Number(status);
        if (Date.now() >= wakeAtMs) {
          await rdb.hset(stateKey, sleepField, "DONE");
          return;
        }
        throw new WorkflowSleepingError(runId, wakeAtMs);
      }

      const wakeAtMs = Date.now() + seconds * 1000;
      await rdb
        .multi()
        .hset(stateKey, sleepField, String(wakeAtMs))
        .hset(stateKey, "_status", "SLEEPING")
        .zadd("gonext:timers", wakeAtMs, runId)
        .expire(stateKey, 60 * 60 * 24 * 7)
        .exec();

      emitCloudTelemetry({ runId, stepId, status: "SLEEPING", wakeAtMs });
      registerCloudTimer(runId, wakeAtMs, options?.callbackUrl);

      throw new WorkflowSleepingError(runId, wakeAtMs);
    },
  };
}

export interface WorkflowContext {
  req: Request;
  step: StepContext;
  runId: string;
}

// Wraps any Next.js App Router POST handler into a crash-proof durable workflow
export function serveWorkflow(
  handler: (ctx: WorkflowContext) => Promise<unknown>,
  opts?: { yieldAfterStep?: boolean }
) {
  const isServerless = Boolean(process.env.VERCEL || process.env.NETLIFY || process.env.AWS_LAMBDA_FUNCTION_NAME);
  const isGoNextNative = Boolean((globalThis as Record<string, unknown>).__GONEXT_NATIVE__);
  const shouldYield = !isGoNextNative && (opts?.yieldAfterStep ?? isServerless);

  return async function POST(req: Request): Promise<Response> {
    const runId = req.headers.get("x-gonext-run-id") || `run_${crypto.randomUUID()}`;
    const rdb = getRedis();
    const stateKey = `gonext:run:${runId}`;

    // Save initial request body & URL in Redis so replayed/chained calls have full input
    let rawBody = await rdb.hget(stateKey, "_input");
    if (rawBody === null) {
      rawBody = await req.text();
      await rdb
        .multi()
        .hset(stateKey, "_input", rawBody)
        .hset(stateKey, "_url", req.url)
        .hset(stateKey, "_status", "RUNNING")
        .expire(stateKey, 60 * 60 * 24 * 7)
        .exec();
    }

    const replayReq = new Request(req.url, {
      method: "POST",
      headers: req.headers,
      body: rawBody || undefined,
    });

    const step = createStep(runId, { yieldAfterStep: shouldYield, callbackUrl: req.url });

    try {
      const result = await handler({ req: replayReq, step, runId });
      await rdb
        .multi()
        .hset(stateKey, "_status", "COMPLETED")
        .hset(stateKey, "_output", JSON.stringify(result ?? null))
        .exec();
      emitCloudTelemetry({ runId, status: "COMPLETED", output: result ?? null });

      return Response.json({ status: "completed", runId, result });
    } catch (err: unknown) {
      if (err instanceof StepYieldError) {
        // Trigger next fresh HTTP call immediately so 1-hour loops never hit serverless timeouts
        fetch(req.url, {
          method: "POST",
          headers: {
            "Content-Type": "application/json",
            "x-gonext-run-id": runId,
          },
        }).catch(() => {});

        return Response.json({ status: "chaining", runId, step: err.completedStepId }, { status: 202 });
      }

      if (err instanceof WorkflowSleepingError) {
        return Response.json({ status: "sleeping", runId, wakeAt: err.wakeAtMs }, { status: 202 });
      }

      const message = err instanceof Error ? err.message : "Workflow execution failed";
      await rdb.hset(stateKey, "_status", "FAILED");
      return Response.json({ status: "failed", runId, error: message }, { status: 500 });
    }
  };
}
