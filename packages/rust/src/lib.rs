use redis::{Commands, RedisResult};
use serde::{de::DeserializeOwned, Serialize};
use serde_json::json;
use std::time::{Duration, SystemTime, UNIX_EPOCH};

pub struct StepContext {
    con: redis::Connection,
    run_id: String,
    state_key: String,
}

impl StepContext {
    pub fn new(redis_url: &str, run_id: &str) -> RedisResult<Self> {
        let client = redis::Client::open(redis_url)?;
        let con = client.get_connection()?;
        Ok(Self {
            con,
            run_id: run_id.to_string(),
            state_key: format!("gonext:run:{}", run_id),
        })
    }

    pub fn run<T, F>(&mut self, step_id: &str, mut f: F) -> Result<T, String>
    where
        T: Serialize + DeserializeOwned,
        F: FnMut() -> Result<T, String>,
    {
        let field = format!("step:{}", step_id);

        // 1. Return cached output if already completed in Redis
        if let Ok(cached) = self.con.hget::<_, _, String>(&self.state_key, &field) {
            if let Ok(val) = serde_json::from_str::<serde_json::Value>(&cached) {
                if let Ok(out) = serde_json::from_value::<T>(val["output"].clone()) {
                    return Ok(out);
                }
            }
        }

        // 2. Execute step and checkpoint output in Redis
        let output = f()?;
        let record = json!({
            "stepId": step_id,
            "status": "COMPLETED",
            "output": output
        });

        let _: () = self.con.hset(&self.state_key, &field, record.to_string()).map_err(|e| e.to_string())?;
        let _: () = self.con.expire(&self.state_key, 7 * 24 * 3600).map_err(|e| e.to_string())?;
        Ok(output)
    }

    pub fn sleep(&mut self, step_id: &str, seconds: u64) -> Result<(), String> {
        let field = format!("sleep:{}", step_id);
        let now_ms = SystemTime::now().duration_since(UNIX_EPOCH).unwrap().as_millis() as u64;

        if let Ok(status) = self.con.hget::<_, _, String>(&self.state_key, &field) {
            if status == "DONE" {
                return Ok(());
            }
            if let Ok(wake_at) = status.parse::<u64>() {
                if now_ms >= wake_at {
                    let _: () = self.con.hset(&self.state_key, &field, "DONE").map_err(|e| e.to_string())?;
                    return Ok(());
                }
                return Err("workflow_sleeping".into());
            }
        }

        let wake_at = now_ms + (seconds * 1000);
        let _: () = self.con.hset(&self.state_key, &field, wake_at.to_string()).map_err(|e| e.to_string())?;
        let _: () = self.con.zadd("gonext:timers", &self.run_id, wake_at).map_err(|e| e.to_string())?;
        Err("workflow_sleeping".into())
    }
}
