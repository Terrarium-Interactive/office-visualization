export type AgentStatus =
  | "idle"
  | "working"
  | "testing"
  | "handoff"
  | "needs_human"
  | "blocked";

export interface AgentState {
  id: string;
  name: string;
  role: string;
  tier: string;
  model: string;
  project_id: string;
  status: AgentStatus | string;
  task: string;
  url: string;
  connected_at: string;
  updated_at: string;
}

export interface StudioLink {
  label?: string;
  name?: string;
  title?: string;
  url?: string;
}

export interface StudioConfig {
  name?: string;
  links?: StudioLink[];
  [key: string]: unknown;
}

export interface SnapshotMessage {
  type: "snapshot";
  studio?: StudioConfig;
  agents: AgentState[];
}

export interface AgentUpsertMessage {
  type: "agent_upsert";
  agent: AgentState;
}

export interface AgentRemoveMessage {
  type: "agent_remove";
  agent_id: string;
}

export type ServerMessage =
  | SnapshotMessage
  | AgentUpsertMessage
  | AgentRemoveMessage;

export type ConnectionState = "connecting" | "connected" | "reconnecting";
