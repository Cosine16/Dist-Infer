import { count, isRecord, timestamp } from "./monitor";
import type { Job } from "./types";

export interface Summary extends Job {
  elapsed_us: number;
  outcome: string;
}
interface Candidate {
  instance: string;
  available: boolean;
  capacity: number;
  in_flight: number;
  reason: string;
}
interface Step {
  stage: string;
  elapsed_us: number;
  cursor?: string;
  reason?: string;
  candidates?: Candidate[];
}
export interface Detail extends Summary {
  debug_wait_us?: number;
  truncated: boolean;
  unsuccessful_rechecks: number;
  steps: Step[];
}

const outcomes = new Set(["processing", "completed", "validation_rejected", "instance_busy", "queue_full",
  "queue_timeout", "scheduler_shutting_down", "canceled", "internal_error", "backend_error",
  "backend_timeout", "backend_unavailable", "debug_timeout", "debug_canceled", "debug_queue_full"]);

function summary(row: unknown): row is Summary {
  return isRecord(row) && typeof row.id === "string" && /^req-[a-f0-9]{16}$/.test(row.id) &&
    typeof row.model === "string" && timestamp(row.started) && count(row.elapsed_us) &&
    typeof row.outcome === "string" && outcomes.has(row.outcome);
}

export function parseRecent(body: unknown, session: string): Summary[] {
  if (!isRecord(body) || body.session !== session || !Array.isArray(body.requests) ||
      body.requests.length > 128 || !body.requests.every(r => summary(r) && r.outcome !== "processing")) {
    throw new Error("invalid request history");
  }
  return body.requests;
}

function validStep(s: unknown): s is Step {
  if (!isRecord(s) || !count(s.elapsed_us)) return false;
  if (s.stage === "decision") {
    return typeof s.reason === "string" && ["pinned", "automatic", "capacity_available"].includes(s.reason) &&
      ((s.cursor === undefined && s.candidates === undefined) ||
      (typeof s.cursor === "string" && Array.isArray(s.candidates) && s.candidates.length <= 32 &&
        s.candidates.every(c => isRecord(c) && typeof c.instance === "string" &&
          typeof c.available === "boolean" && count(c.in_flight) && count(c.capacity) &&
          typeof c.reason === "string" && ["unchecked", "full", "unavailable", "selected", "not_target"].includes(c.reason))));
  }
  if (s.cursor !== undefined || s.candidates !== undefined) return false;
  if (s.stage === "finished" && s.reason === "fifo") return true;
  if (s.stage === "queued") return s.reason === "fifo" || s.reason === "no_capacity";
  return s.reason === undefined && typeof s.stage === "string" &&
    ["received", "validation", "dispatched", "executed", "finished", "debug_hit", "debug_released",
      "debug_disconnected", "debug_shutdown", "debug_canceled", "debug_timeout"].includes(s.stage);
}

export function parseDetail(body: unknown, session: string, id: string): Detail {
  if (!isRecord(body) || body.session !== session || !summary(body) || body.id !== id ||
      typeof body.truncated !== "boolean" || !count(body.unsuccessful_rechecks) ||
      !Array.isArray(body.steps) || body.steps.length < 2 || body.steps.length > 10 ||
      !body.steps.every(validStep)) throw new Error("invalid request trace");
  const steps = body.steps;
  if ((body.debug_wait_us !== undefined || steps.some(s => s.stage === "debug_hit")) &&
      (!count(body.debug_wait_us) || Number(body.debug_wait_us) > body.elapsed_us)) throw new Error("invalid debug duration");
  if (steps[0].stage !== "received" || steps[1].stage !== "validation" ||
      steps.some((s,i) => s.elapsed_us > body.elapsed_us || s.elapsed_us < (steps[i-1]?.elapsed_us ?? 0) ||
        (s.stage === "finished") !== (body.outcome !== "processing" && i === steps.length - 1))) {
    throw new Error("invalid timeline");
  }
  return body as unknown as Detail;
}
