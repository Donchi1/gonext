"use gonext";

const { step } = require("@gonext/core");

export async function POST(req) {
  const locked = await step.run("lock-auction", () => ({ locked: true }));
  return { status: "completed", locked };
}
