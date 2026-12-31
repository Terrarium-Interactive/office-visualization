import "./style.css";
import type {
  AgentState,
  ConnectionState,
  ServerMessage,
  StudioConfig,
  StudioLink,
} from "./types";
import { HubClient } from "./ws";

const KNOWN_STATUSES = new Set([
  "idle",
  "working",
  "testing",
  "handoff",
  "needs_human",
  "blocked",
]);

const STATUS_LABELS: Record<string, string> = {
  idle: "Idle",
  working: "Working",
  testing: "Testing",
  handoff: "Handoff",
  needs_human: "Needs Human",
  blocked: "Blocked",
};

const agents = new Map<string, AgentState>();
let studioConfig: StudioConfig = {};
let connectionState: ConnectionState = "connecting";

function parseSafeHttpUrl(raw: string | undefined): string | null {
  if (!raw) {
    return null;
  }
  const trimmed = raw.trim();
  if (!trimmed) {
    return null;
  }
  try {
    const parsed = new URL(trimmed);
    if (parsed.protocol === "http:" || parsed.protocol === "https:") {
      return parsed.href;
    }
  } catch {
    return null;
  }
  return null;
}

function formatRelativeTime(isoString: string, nowMs: number): string {
  const ts = Date.parse(isoString);
  if (Number.isNaN(ts)) {
    return "—";
  }
  const diffSec = Math.max(0, Math.floor((nowMs - ts) / 1000));
  if (diffSec < 5) {
    return "just now";
  }
  if (diffSec < 60) {
    return `${diffSec}s ago`;
  }
  const diffMin = Math.floor(diffSec / 60);
  if (diffMin < 60) {
    return `${diffMin}m ago`;
  }
  const diffHr = Math.floor(diffMin / 60);
  if (diffHr < 24) {
    return `${diffHr}h ago`;
  }
  const diffDays = Math.floor(diffHr / 24);
  return `${diffDays}d ago`;
}

function compareStrings(a: string, b: string): number {
  return a.localeCompare(b, undefined, { sensitivity: "base", numeric: true });
}

function getSortedAgents(): AgentState[] {
  return Array.from(agents.values()).sort((a, b) => {
    const projCmp = compareStrings(a.project_id || "", b.project_id || "");
    if (projCmp !== 0) {
      return projCmp;
    }
    const nameCmp = compareStrings(a.name || "", b.name || "");
    if (nameCmp !== 0) {
      return nameCmp;
    }
    return compareStrings(a.id, b.id);
  });
}

function extractStudioLinks(config: StudioConfig): Array<{ label: string; href: string }> {
  if (!Array.isArray(config.links)) {
    return [];
  }
  const result: Array<{ label: string; href: string }> = [];
  for (const item of config.links as StudioLink[]) {
    if (typeof item !== "object" || item === null) {
      continue;
    }
    const href = parseSafeHttpUrl(typeof item.url === "string" ? item.url : undefined);
    if (!href) {
      continue;
    }
    const rawLabel =
      (typeof item.label === "string" && item.label.trim()) ||
      (typeof item.name === "string" && item.name.trim()) ||
      (typeof item.title === "string" && item.title.trim()) ||
      href;
    result.push({ label: rawLabel, href });
  }
  return result;
}

// Build static page shell once using safe DOM APIs.
const appRoot = document.getElementById("app");
if (!appRoot) {
  throw new Error("Missing #app mount point");
}

const layout = document.createElement("div");
layout.className = "layout";

const header = document.createElement("header");
header.className = "header";

const headerLeft = document.createElement("div");
headerLeft.className = "header-left";

const titleEl = document.createElement("h1");
titleEl.className = "studio-title";
titleEl.textContent = "Office Visualization";

const linksNav = document.createElement("nav");
linksNav.className = "studio-links";
linksNav.setAttribute("aria-label", "Studio links");

headerLeft.append(titleEl, linksNav);

const headerRight = document.createElement("div");
headerRight.className = "header-meta";

const countBadge = document.createElement("span");
countBadge.className = "meta-pill count-pill";

const statusBadge = document.createElement("span");
statusBadge.className = "meta-pill connection-pill";

const statusDot = document.createElement("span");
statusDot.className = "status-dot";
statusDot.setAttribute("aria-hidden", "true");

const statusText = document.createElement("span");
statusBadge.append(statusDot, statusText);

headerRight.append(countBadge, statusBadge);
header.append(headerLeft, headerRight);

const main = document.createElement("main");
main.className = "main";

const tableCard = document.createElement("section");
tableCard.className = "card";

const tableScroll = document.createElement("div");
tableScroll.className = "table-scroll";

const table = document.createElement("table");
table.className = "agents-table";

const thead = document.createElement("thead");
const headRow = document.createElement("tr");
const columns = [
  "Name",
  "Role / Tier",
  "Model",
  "Project",
  "Status",
  "Current Task",
  "Updated",
];
for (const col of columns) {
  const th = document.createElement("th");
  th.scope = "col";
  th.textContent = col;
  headRow.append(th);
}
thead.append(headRow);

const tbody = document.createElement("tbody");
table.append(thead, tbody);
tableScroll.append(table);

const emptyState = document.createElement("div");
emptyState.className = "empty-state";

const emptyTitle = document.createElement("p");
emptyTitle.className = "empty-title";
emptyTitle.textContent = "No agents online";

const emptySubtitle = document.createElement("p");
emptySubtitle.className = "empty-subtitle";
emptySubtitle.textContent = "Connected AI agents will appear here in real time.";

emptyState.append(emptyTitle, emptySubtitle);
tableCard.append(tableScroll, emptyState);
main.append(tableCard);
layout.append(header, main);
appRoot.append(layout);

function renderHeader(): void {
  const name =
    typeof studioConfig.name === "string" && studioConfig.name.trim()
      ? studioConfig.name.trim()
      : "Office Visualization";
  titleEl.textContent = name;
  document.title = name;

  const links = extractStudioLinks(studioConfig);
  linksNav.replaceChildren();
  linksNav.hidden = links.length === 0;
  for (const link of links) {
    const a = document.createElement("a");
    a.className = "studio-link";
    a.href = link.href;
    a.target = "_blank";
    a.rel = "noopener noreferrer";
    a.textContent = link.label;
    linksNav.append(a);
  }

  const onlineCount = agents.size;
  countBadge.textContent = `${onlineCount} ${onlineCount === 1 ? "agent" : "agents"} online`;

  statusBadge.dataset.state = connectionState;
  if (connectionState === "connected") {
    statusText.textContent = "Connected";
  } else if (connectionState === "connecting") {
    statusText.textContent = "Connecting...";
  } else {
    statusText.textContent = "Reconnecting...";
  }
}

function createRoleTierCell(agent: AgentState): HTMLTableCellElement {
  const td = document.createElement("td");
  const role = agent.role?.trim() || "";
  const tier = agent.tier?.trim() || "";
  if (role && tier) {
    const roleSpan = document.createElement("span");
    roleSpan.textContent = role;
    const sep = document.createElement("span");
    sep.className = "muted-sep";
    sep.textContent = " / ";
    const tierSpan = document.createElement("span");
    tierSpan.className = "tier-text";
    tierSpan.textContent = tier;
    td.append(roleSpan, sep, tierSpan);
  } else if (role || tier) {
    td.textContent = role || tier;
  } else {
    td.className = "muted";
    td.textContent = "—";
  }
  return td;
}

function createStatusCell(status: string): HTMLTableCellElement {
  const td = document.createElement("td");
  const normalized = KNOWN_STATUSES.has(status) ? status : "unknown";
  const badge = document.createElement("span");
  badge.className = `status-badge status-${normalized}`;
  badge.textContent = STATUS_LABELS[status] || status || "Unknown";
  td.append(badge);
  return td;
}

function createTaskCell(agent: AgentState): HTMLTableCellElement {
  const td = document.createElement("td");
  td.className = "task-cell";
  const taskText = agent.task?.trim() || "";
  const safeHref = parseSafeHttpUrl(agent.url);

  if (safeHref) {
    const link = document.createElement("a");
    link.className = "task-link";
    link.href = safeHref;
    link.target = "_blank";
    link.rel = "noopener noreferrer";
    link.textContent = taskText || safeHref;
    td.append(link);
  } else if (taskText) {
    td.textContent = taskText;
  } else {
    td.className = "task-cell muted";
    td.textContent = "—";
  }
  return td;
}

function renderTable(): void {
  const sorted = getSortedAgents();
  const nowMs = Date.now();

  if (sorted.length === 0) {
    tableScroll.hidden = true;
    emptyState.hidden = false;
    emptyTitle.textContent =
      connectionState === "connected" ? "No agents online" : "Waiting for hub connection...";
    emptySubtitle.textContent =
      connectionState === "connected"
        ? "Connected AI agents will appear here in real time."
        : "Trying to connect to the live status stream.";
    tbody.replaceChildren();
    return;
  }

  tableScroll.hidden = false;
  emptyState.hidden = true;

  const fragment = document.createDocumentFragment();
  for (const agent of sorted) {
    const tr = document.createElement("tr");

    const nameTd = document.createElement("td");
    nameTd.className = "name-cell";
    const nameMain = document.createElement("span");
    nameMain.className = "agent-name";
    nameMain.textContent = agent.name?.trim() || agent.id;
    nameTd.append(nameMain);

    const roleTd = createRoleTierCell(agent);

    const modelTd = document.createElement("td");
    modelTd.className = agent.model?.trim() ? "mono-cell" : "muted";
    modelTd.textContent = agent.model?.trim() || "—";

    const projectTd = document.createElement("td");
    projectTd.className = agent.project_id?.trim() ? "project-cell" : "muted";
    projectTd.textContent = agent.project_id?.trim() || "—";

    const statusTd = createStatusCell(agent.status);
    const taskTd = createTaskCell(agent);

    const updatedTd = document.createElement("td");
    updatedTd.className = "updated-cell";
    updatedTd.dataset.updatedAt = agent.updated_at || "";
    updatedTd.title = agent.updated_at || "";
    updatedTd.textContent = formatRelativeTime(agent.updated_at, nowMs);

    tr.append(nameTd, roleTd, modelTd, projectTd, statusTd, taskTd, updatedTd);
    fragment.append(tr);
  }

  tbody.replaceChildren(fragment);
}

function refreshRelativeTimes(): void {
  const nowMs = Date.now();
  const cells = tbody.querySelectorAll<HTMLTableCellElement>("td.updated-cell");
  for (const cell of cells) {
    const iso = cell.dataset.updatedAt || "";
    cell.textContent = formatRelativeTime(iso, nowMs);
  }
}

function handleMessage(msg: ServerMessage): void {
  switch (msg.type) {
    case "snapshot": {
      studioConfig = msg.studio && typeof msg.studio === "object" ? msg.studio : {};
      agents.clear();
      for (const agent of msg.agents) {
        if (agent && typeof agent.id === "string" && agent.id) {
          agents.set(agent.id, agent);
        }
      }
      renderHeader();
      renderTable();
      break;
    }
    case "agent_upsert": {
      if (msg.agent && typeof msg.agent.id === "string" && msg.agent.id) {
        agents.set(msg.agent.id, msg.agent);
        renderHeader();
        renderTable();
      }
      break;
    }
    case "agent_remove": {
      if (agents.delete(msg.agent_id)) {
        renderHeader();
        renderTable();
      }
      break;
    }
  }
}

renderHeader();
renderTable();

const client = new HubClient({
  onMessage: handleMessage,
  onStateChange: (state) => {
    connectionState = state;
    renderHeader();
    if (agents.size === 0) {
      renderTable();
    }
  },
});

client.start();
window.setInterval(refreshRelativeTimes, 1000);
