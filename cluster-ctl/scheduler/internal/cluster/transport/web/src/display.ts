import type { MonitorBackendInstance } from "./types";

export function clock(at: string) {
  return new Date(at).toLocaleTimeString("zh-CN", { hour12: false });
}

export function elapsed(start: string, end: string) {
  return Math.max(0, (Date.parse(end) - Date.parse(start)) / 1000).toFixed(1) + " 秒";
}

export function diagnosis(node: MonitorBackendInstance) {
  const last = node.probes.at(-1);
  if (!last) return "尚未收到探测结果，首次检查通过后自动接入。";
  return (last.ok ? "心跳成功但节点仍不可用，请核对推理连接与执行超时日志。" :
    "心跳失败，请检查节点网络及推理服务的健康接口是否返回正常状态。") +
    "调度器已暂停分配新作业，有效探测通过后自动恢复。";
}

export const events = new Map([
  ["completed", "推理完成"], ["available", "节点可用"], ["demoted", "执行异常，暂停分配"],
  ["probe_failed", "心跳失败"], ["queue_timeout", "排队超时"], ["instance_busy", "指定实例繁忙或不可用"], ["queue_full", "队列已满"],
  ["backend_unavailable", "连接失败或请求取消"], ["backend_timeout", "推理超时"],
  ["backend_error", "推理响应异常"], ["internal_error", "内部错误"],
  ["scheduler_shutting_down", "调度器正在关闭"], ["canceled", "请求已取消"],
]);
