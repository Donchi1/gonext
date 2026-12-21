import os
import json
import time
import uuid
import urllib.request
import redis


class WorkflowSleepingError(Exception):
    def __init__(self, run_id: str, wake_at_ms: int):
        self.run_id = run_id
        self.wake_at_ms = wake_at_ms
        super().__init__(f"Workflow {run_id} sleeping until {wake_at_ms}")


class StepContext:
    def __init__(self, rdb: redis.Redis, run_id: str, api_key: str = "", cloud_url: str = ""):
        self.rdb = rdb
        self.run_id = run_id
        self.state_key = f"gonext:run:{run_id}"
        self.api_key = api_key or os.getenv("GONEXT_API_KEY", "")
        self.cloud_url = cloud_url or os.getenv("GONEXT_CLOUD_URL", "https://gonext.run")

    def _emit_telemetry(self, payload: dict):
        if not self.api_key:
            return
        try:
            req = urllib.request.Request(
                f"{self.cloud_url}/v1/telemetry",
                data=json.dumps(payload).encode("utf-8"),
                headers={
                    "Content-Type": "application/json",
                    "Authorization": f"Bearer {self.api_key}",
                },
                method="POST",
            )
            urllib.request.urlopen(req, timeout=2)
        except Exception:
            pass

    def run(self, step_id: str, fn, retries: int = 3):
        # 1. Return cached output if step already succeeded
        cached = self.rdb.hget(self.state_key, f"step:{step_id}")
        if cached is not None:
            return json.loads(cached).get("output")

        # 2. Execute with exponential backoff retries
        start = time.time()
        last_err = None
        for attempt in range(retries + 1):
            try:
                output = fn()
                duration_ms = int((time.time() - start) * 1000)
                record = {
                    "stepId": step_id,
                    "status": "COMPLETED",
                    "output": output,
                    "durationMs": duration_ms,
                }
                pipe = self.rdb.pipeline()
                pipe.hset(self.state_key, f"step:{step_id}", json.dumps(record))
                pipe.hset(self.state_key, "_status", "RUNNING")
                pipe.expire(self.state_key, 7 * 24 * 3600)
                pipe.execute()

                self._emit_telemetry({"runId": self.run_id, **record})
                return output
            except Exception as err:
                last_err = err
                if attempt < retries:
                    time.sleep(0.2 * (2 ** attempt))

        self.rdb.hset(
            self.state_key,
            f"step:{step_id}",
            json.dumps({"stepId": step_id, "status": "FAILED", "error": str(last_err)}),
        )
        raise last_err

    def sleep(self, step_id: str, seconds: int):
        sleep_field = f"sleep:{step_id}"
        status = self.rdb.hget(self.state_key, sleep_field)

        if status == "DONE":
            return
        if status is not None:
            wake_at_ms = int(status)
            if int(time.time() * 1000) >= wake_at_ms:
                self.rdb.hset(self.state_key, sleep_field, "DONE")
                return
            raise WorkflowSleepingError(self.run_id, wake_at_ms)

        wake_at_ms = int((time.time() + seconds) * 1000)
        pipe = self.rdb.pipeline()
        pipe.hset(self.state_key, sleep_field, str(wake_at_ms))
        pipe.hset(self.state_key, "_status", "SLEEPING")
        pipe.zadd("gonext:timers", {self.run_id: wake_at_ms})
        pipe.expire(self.state_key, 7 * 24 * 3600)
        pipe.execute()

        self._emit_telemetry({"runId": self.run_id, "stepId": step_id, "status": "SLEEPING", "wakeAtMs": wake_at_ms})
        raise WorkflowSleepingError(self.run_id, wake_at_ms)


def run_workflow(fn, run_id: str = "", redis_url: str = ""):
    rdb = redis.from_url(redis_url or os.getenv("REDIS_URL", "redis://localhost:6379"), decode_responses=True)
    rid = run_id or f"run_{uuid.uuid4().hex[:12]}"
    step = StepContext(rdb, rid)

    try:
        result = fn(step)
        rdb.hset(f"gonext:run:{rid}", "_status", "COMPLETED")
        return {"status": "completed", "runId": rid, "result": result}
    except WorkflowSleepingError as e:
        return {"status": "sleeping", "runId": rid, "wakeAt": e.wake_at_ms}
