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

export interface InstanceMetrics {
  running: number;
  succeeded: number;
  failed: number;
  canceled: number;
  timeouts: number;
  unavailable: number;
  average_us?: number | null;
  last_us?: number | null;
  updated_at?: string | null;
  stale: boolean;
}

export interface MonitorBackendInstance {
  instance_id: string;
  available: boolean;
  capacity: number;
  probing: boolean;
  probes: { at: string; ok: boolean }[];
  jobs: Job[];
  metrics?: InstanceMetrics;
}

export interface MonitorConfiguration {
  model_count: number;
  model_ids: string[];
}

export interface Service {
  instance: string;
  models: string[];
  auto: boolean;
}

export interface Device {
  heartbeat?: {
    status: "online" | "expired" | "offline";
    seen: string;
    arch?: string;
    cpus?: number;
  };
  id: string;
  label: string;
  kind: "pc" | "board" | "server";
  tags: string[];
  services: Service[];
  parent: string;
  link: string;
  stream_configured: boolean;
}

export interface MonitorStatus {
  session?: string;
  devices?: Device[];
  streams?: Record<string, boolean | null>;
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
