#!/usr/bin/env node
const fs = require("fs");
const path = require("path");

const appName = process.argv[2] || "my-gonext-app";
const targetDir = path.resolve(process.cwd(), appName);

const files = {
  ".gitignore": "node_modules\n.next\n.gonext\n.env*.local\n",
  ".cursorrules": `# goNext AI & Vibe-Coder Rules
- Use standard Next.js App Router for React UI pages.
- Add "use gonext"; at line 1 of any route.js/ts needing zero timeouts, AI streaming, or high concurrency.
- Import { serveWorkflow } from "@gonext/core" and use step.run() + step.sleep() for durable background jobs and timers.
- Write plain English in app/infra.prompt to declare WebSocket rooms, Redis KV stores, or cron jobs.
`,
  "package.json": JSON.stringify(
    {
      name: appName,
      version: "0.1.0",
      private: true,
      scripts: {
        dev: "gonext dev",
        build: "gonext build && next build",
        start: "next start",
      },
      dependencies: {
        "@gonext/cli": "^0.1.0",
        "@gonext/core": "^0.1.0",
        next: "^15.0.0",
        react: "^19.0.0",
        "react-dom": "^19.0.0",
      },
    },
    null,
    2
  ),
  "app/infra.prompt": `Create a live websocket room at /ws/auction/:id that handles 10,000 bidders.\nAdd a fast redis key-value store called auction-locks that never evicts keys.\n`,
  "app/api/stream/route.js": `"use gonext";\n\nexport async function POST(req) {\n  return { ok: true, runtime: "goNext Zero-Timeout", body: JSON.parse(req.body || "{}") };\n}\n`,
  "app/api/auction/close/route.js": `"use gonext";\nimport { serveWorkflow } from "@gonext/core";\n\nexport const POST = serveWorkflow(async ({ req, step }) => {\n  const { auctionId = "auc_01", durationSeconds = 5 } = await req.json();\n  const lock = await step.run("lock-auction", async () => ({ auctionId, locked: true }));\n  await step.sleep("wait-countdown", durationSeconds);\n  const winner = await step.run("settle-winner", async () => ({ auctionId, winnerId: "user_42", settled: true }));\n  return { lock, winner };\n});\n`,
};

for (const [relPath, content] of Object.entries(files)) {
  const fullPath = path.join(targetDir, relPath);
  fs.mkdirSync(path.dirname(fullPath), { recursive: true });
  fs.writeFileSync(fullPath, content, "utf8");
}

console.log(`\n🚀 Created ${appName} with goNext!\n\nNext steps:\n  cd ${appName}\n  npm install\n  npm run dev\n`);
