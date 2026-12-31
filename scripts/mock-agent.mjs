#!/usr/bin/env node

/**
 * Local simulator for office-visualization.
 * Spawns 3 mock agents using Node 22+ built-in WebSocket, cycles their
 * statuses/tasks, and periodically disconnects & reconnects agents one by one.
 *
 * Usage:
 *   AGENT_SHARED_SECRET=dev-secret node scripts/mock-agent.mjs
 */

const WS_URL = process.env.WS_URL || "ws://localhost:8080/ws/agent";
const SECRET = process.env.AGENT_SHARED_SECRET || "dev-secret";
const CYCLE_MS = Number(process.env.CYCLE_MS || 2500);
const OFFLINE_MS = Number(process.env.OFFLINE_MS || 4500);

if (typeof WebSocket !== "function") {
  console.error("Error: Node 22+ with global WebSocket is required.");
  process.exit(1);
}

const AGENT_PROFILES = [
  {
    init: {
      id: "dev-1",
      name: "Alex",
      role: "developer",
      tier: "senior",
      model: "claude-sonnet",
      project_id: "game-alpha",
    },
    steps: [
      {
        status: "working",
        task: "Issue #42: Combat loop state machine",
        url: "https://github.com/Terrarium-Interactive/game-alpha/issues/42",
      },
      {
        status: "testing",
        task: "PR #48: Run combat balance suite",
        url: "https://github.com/Terrarium-Interactive/game-alpha/pull/48",
      },
      {
        status: "handoff",
        task: "PR #48 ready for QA verification",
        url: "https://github.com/Terrarium-Interactive/game-alpha/pull/48",
      },
      {
        status: "idle",
        task: null,
        url: null,
      },
    ],
  },
  {
    init: {
      id: "qa-1",
      name: "Mira",
      role: "qa",
      tier: "middle",
      model: "gpt-4.1",
      project_id: "game-alpha",
    },
    steps: [
      {
        status: "testing",
        task: "Verify save/load regression matrix",
        url: "https://github.com/Terrarium-Interactive/game-alpha/issues/51",
      },
      {
        status: "needs_human",
        task: "Needs design sign-off on HUD scaling",
        url: "https://github.com/Terrarium-Interactive/game-alpha/issues/55",
      },
      {
        status: "working",
        task: "Record deterministic repro for desync",
        url: "https://github.com/Terrarium-Interactive/game-alpha/issues/57",
      },
    ],
  },
  {
    init: {
      id: "ops-1",
      name: "Kai",
      role: "architect",
      tier: "principal",
      model: "gemini-2.5-pro",
      project_id: "studio-infra",
    },
    steps: [
      {
        status: "working",
        task: "Tune Cloudflare Pages edge caching",
        url: "https://github.com/Terrarium-Interactive/office-visualization/issues/3",
      },
      {
        status: "blocked",
        task: "Waiting on staging DNS propagation",
        url: "",
      },
      {
        status: "working",
        project_id: "game-beta",
        task: "Draft multiplayer lobby protocol",
        url: "https://github.com/Terrarium-Interactive/game-beta/issues/1",
      },
      {
        status: "idle",
        project_id: "studio-infra",
        task: null,
        url: null,
      },
    ],
  },
];

let stopping = false;
const activeSockets = new Set();
const activeTimers = new Set();

function sleep(ms) {
  return new Promise((resolve) => {
    const timer = setTimeout(() => {
      activeTimers.delete(timer);
      resolve();
    }, ms);
    activeTimers.add(timer);
  });
}

function connectAgent(profile) {
  return new Promise((resolve, reject) => {
    const ws = new WebSocket(WS_URL, {
      headers: {
        Authorization: `Bearer ${SECRET}`,
      },
    });
    activeSockets.add(ws);

    const onOpen = () => {
      cleanup();
      ws.send(JSON.stringify({ type: "init", agent: profile.init }));
      console.log(`[${profile.init.id}] connected (${profile.init.name})`);
      resolve(ws);
    };

    const onError = (err) => {
      cleanup();
      activeSockets.delete(ws);
      reject(err?.error || new Error("WebSocket connection failed"));
    };

    const onClose = () => {
      activeSockets.delete(ws);
    };

    const cleanup = () => {
      ws.removeEventListener("open", onOpen);
      ws.removeEventListener("error", onError);
    };

    ws.addEventListener("open", onOpen);
    ws.addEventListener("error", onError);
    ws.addEventListener("close", onClose);
  });
}

async function runAgent(profile, index) {
  let stepIdx = 0;

  // Stagger startup slightly so initial upserts are clearly visible.
  await sleep(index * 400);

  while (!stopping) {
    let ws;
    try {
      ws = await connectAgent(profile);
    } catch (err) {
      if (stopping) {
        return;
      }
      console.error(
        `[${profile.init.id}] connect error: ${err.message}; retrying in 2s`
      );
      await sleep(2000);
      continue;
    }

    const updatesBeforeDisconnect = profile.steps.length + index;
    for (let i = 0; i < updatesBeforeDisconnect && !stopping; i += 1) {
      await sleep(CYCLE_MS + index * 300);
      if (stopping || ws.readyState !== WebSocket.OPEN) {
        break;
      }
      const step = profile.steps[stepIdx % profile.steps.length];
      stepIdx += 1;
      const payload = { type: "update", ...step };
      ws.send(JSON.stringify(payload));
      console.log(
        `[${profile.init.id}] -> ${step.status}${step.task ? ` (${step.task})` : ""}`
      );
    }

    if (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING) {
      ws.close(1000, "simulated offline window");
    }
    activeSockets.delete(ws);

    if (stopping) {
      return;
    }

    console.log(
      `[${profile.init.id}] disconnected; reconnecting in ${OFFLINE_MS}ms`
    );
    await sleep(OFFLINE_MS);
  }
}

function shutdown(signal) {
  if (stopping) {
    return;
  }
  stopping = true;
  console.log(`\nReceived ${signal}, closing mock agents...`);
  for (const timer of activeTimers) {
    clearTimeout(timer);
  }
  activeTimers.clear();
  for (const ws of activeSockets) {
    try {
      ws.close(1000, "mock runner stopped");
    } catch {
      // Ignore already-closed sockets
    }
  }
  activeSockets.clear();
}

process.on("SIGINT", () => shutdown("SIGINT"));
process.on("SIGTERM", () => shutdown("SIGTERM"));

console.log(`Starting ${AGENT_PROFILES.length} mock agents -> ${WS_URL}`);
await Promise.all(AGENT_PROFILES.map((profile, idx) => runAgent(profile, idx)));
console.log("All mock agents stopped.");
