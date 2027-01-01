"use gonext";

export async function POST(req) {
  return {
    ok: true,
    runtime: "goNext Zero-Timeout",
    received: JSON.parse(req.body || "{}"),
  };
}
