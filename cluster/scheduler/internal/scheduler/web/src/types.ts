export interface MonitorBackendInstance {
  instance_id: string;
  available: boolean;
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
