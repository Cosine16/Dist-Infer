export interface Job {
  id: string;
  model: string;
  started: string;
}

export interface MonitorEvent {
  at: string;
  instance: string;
  kind: string;
  id: string;
  model: string;
}

export interface MonitorBackendInstance {
  instance_id: string;
  available: boolean;
  capacity: number;
  probing: boolean;
  probes: { at: string; ok: boolean }[];
  jobs: Job[];
}

export interface MonitorConfiguration {
  model_count: number;
  model_ids: string[];
}

export interface MonitorStatus {
  instance_id: string;
  alive: boolean;
  ready: boolean;
  observed_at: string;
  refresh_interval_ms: number;
  events: MonitorEvent[];
  waiting: Record<string, number>;
  probe_interval_ms: number;
  configuration: MonitorConfiguration;
  backend_instances: MonitorBackendInstance[];
}

export type MonitorPhase = "loading" | "healthy" | "unhealthy" | "stale" | "unknown";

export interface MonitorState {
  phase: MonitorPhase;
  snapshot: MonitorStatus | null;
  lastSuccessAt: number | null;
  refreshing: boolean;
  error: string | null;
}
