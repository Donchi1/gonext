# ⚡ goNext

**Zero-timeout polyglot runtime (Go, Rust, JS), 10k WebSockets, plain-English `.prompt` infrastructure, and open-source durable workflows for Next.js & multi-platform apps.**

Stop gluing together Vercel, Inngest, Pusher, Terraform, and separate backend repositories. Keep your Next.js App Router—and whenever a route needs **sub-millisecond latency (~0.69ms)**, **zero execution timeouts**, **10,000+ concurrent WebSockets**, or **autonomous AI background workflows**, drop in `"use gonext"`, `route.go`, `route.rs`, or `infra.prompt`.

---

## 🔥 Why Developers & AI Builders Choose goNext

| Capability | Traditional Stack (Next.js + Inngest + Pusher + Terraform) | **goNext** |
| :--- | :--- | :--- |
| **Execution Timeouts** | Serverless functions die at 10s–60s; long AI agents fail | **Zero timeouts** — Warm Go/Rust workers & Firecracker microVMs |
| **Polyglot Routing** | Requires separate repo, Docker, CORS, and auth setup | **File-system native** — Drop `route.go`, `route.rs`, or `route.js` in `app/` |
| **Durable AI Agents** | \$50–\$250+/mo SaaS lock-in & HTTP callback overhead | **Free & Open Source (`@gonext/core`)** using your own Redis |
| **Realtime WebSockets** | Requires external Pusher/Ably setup | **Built-in `/ws/*` Room Hub** backed by Redis Pub/Sub |
| **Infrastructure** | Hundreds of lines of HCL/YAML boilerplate | **Plain-English `infra.prompt`** compiled to `.tf.json` |
| **Web, Mobile & Desktop** | Tightly coupled to React Server Actions | **Universal HTTPS/WSS URLs** + auto-generated TS & Flutter SDKs |

---

## ⚡ Quickstart (30 Seconds)

### Option A: Full `goNext` Polyglot Runtime
```bash
npx create-gonext-app my-app
cd my-app
npm install
npm run dev
```
* **Your Next.js Frontend:** `http://localhost:3000`
* **Visual Local Inspector & Load Tester:** `http://localhost:3000/_gonext` (Inspect live routes, test 25+ concurrent requests, and benchmark Go, Rust, and JS latencies side-by-side).

### Option B: Standalone Durable Workflows Only (`@gonext/core`)
Already have a Next.js or Node.js app on Vercel, Railway, or AWS? Install just the open-source core package to replace Inngest using your existing Redis:
```bash
npm install @gonext/core ioredis
```

---

## 🛠 Core Features & Architecture

### 1. Zero-Timeout JavaScript (`"use gonext"`)
Add `"use gonext";` at line 1 of any `app/api/**/route.js` or `route.ts`. `goNext` bundles it with embedded `esbuild` and runs it inside an isolated Go-hosted runtime with **no 60-second serverless timeout**:

```javascript
"use gonext";

export async function POST(req) {
  const data = JSON.parse(req.body || "{}");
  return { ok: true, runtime: "goNext Zero-Timeout", data };
}
```

### 2. Autonomous AI Background Tasks & Task Splitting (`@gonext/core`)
Give an AI agent a multi-hour job before going to sleep. `goNext` splits tasks into checkpointed `step.run()` steps (sequential or parallel fan-out) and suspends during `step.sleep()` at **\$0.00 compute cost**:

```typescript
"use gonext";

import { serveWorkflow } from "@gonext/core";

export const POST = serveWorkflow(async ({ req, step }) => {
  const { topic, urls } = await req.json();

  // Step 1: Parallel AI Sub-Agent Fan-Out (runs concurrently, cached per step in Redis)
  const summaries = await Promise.all(
    urls.map((url: string, i: number) =>
      step.run(`agent-research-${i}`, async () => {
        const res = await fetch(url);
        return await res.text();
      })
    )
  );

  // Step 2: Zero-compute sleep — survives server restarts & browser close
  await step.sleep("wait-until-morning", 3600);

  // Step 3: Deliver final report automatically on wake-up
  const report = await step.run("send-report", async () => {
    return { topic, analyzedCount: summaries.length, delivered: true };
  });

  return report;
});
```

#### Self-Hosted Wake-Up & Step Inspector (`app/api/gonext/route.ts`)
For standalone Next.js projects not using the `goNext` CLI:
```typescript
import { createNextHandler } from "@gonext/core/next";

export const { GET, POST } = createNextHandler();
```
* **VPS / Railway / Docker (`next start`):** Automatically wakes timers every 1s in memory.
* **Serverless (Vercel / Netlify):** Ping `GET /api/gonext` via Cron, or set `GONEXT_API_KEY` for **100ms cloud wake-ups + hosted visual step replay**.

### 3. Persistent Warm Go & Rust Workers (`route.go` / `route.rs`)
Drop a `route.go` or `route.rs` file right inside `app/api/`. `goNext` compiles it into a **persistent warm worker** kept hot in memory over NDJSON pipes—delivering sub-millisecond execution on the exact same URL:

```go
// app/api/bid/route.go
package main

import (
	"bufio"
	"encoding/json"
	"os"
)

func main() {
	scanner := bufio.NewScanner(os.Stdin)
	enc := json.NewEncoder(os.Stdout)
	for scanner.Scan() {
		_ = enc.Encode(map[string]any{"ok": true, "engine": "Warm Go Worker"})
	}
}
```

### 4. Plain-English Infrastructure (`app/infra.prompt`)
Write normal English (even with typos) or valid Terraform HCL inside `app/infra.prompt`. `goNext` silently compiles it into deterministic `.tf.json`:
```text
Create a live websocket room at /ws/auction/:id that handles 10,000 bidders.
Add a fast redis key-value store called auction-locks that never evicts keys.
```

### 5. Universal Cross-Platform URLs & Auto-Generated SDKs
Every deployed route gets a live HTTPS/WSS URL (`https://<project>.gonext.run/api/...`) usable from any language, plus auto-generated typed clients in `.gonext/sdk/`:
* **TypeScript / React Native / Expo:** `.gonext/sdk/client.ts`
* **Flutter (iOS & Android):** `.gonext/sdk/gonext_client.dart`

---

## 🤖 Built for Vibe Coders (Cursor, Claude Code, Windsurf)
Run `npx gonext init` in any project to generate `.cursorrules` and `CLAUDE.md` so AI coding editors automatically use `"use gonext"`, `serveWorkflow()`, and `infra.prompt`.

---

## 💰 Open-Core Architecture & Tiers
1. **Open Source (`@gonext/core` & `@gonext/cli` — MIT License):** Free forever using your own Redis and infrastructure.
2. **Cloud API Key (`GONEXT_API_KEY` — \$9/mo):** Keep your existing Vercel/AWS/Python/Go hosting and unlock our **100ms Cloud Timer Scheduler**, **Hosted Visual Step Replay Dashboard**, and **30-day run history**.
3. **goNext Cloud Runtime (\$19/mo + usage):** Full **Firecracker microVMs**, zero execution timeouts, **10k+ WebSocket rooms**, and 1-click `git push` deploys via GitHub Actions.

---

## 📄 License
MIT License — Built for developers, real-time builders, and AI engineers.
