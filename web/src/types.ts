export type Finding = {
  package: string;
  version: string;
  dimension: string;
  rule_id: string;
  severity: string;
  explanation: string;
  source: string;
  observed_at: string;
  evidence: unknown;
  path: string[];
  direct: boolean;
};
export type Coverage = {
  state: string;
  expected: number;
  observed: number;
  errors: string[];
};
export type Report = {
  package?: string;
  version?: string;
  dataset?: string;
  scan_id: string;
  status: string;
  observed_at: string;
  scoring_version: string;
  findings: Finding[];
  coverage: Record<string, Coverage>;
  complexity: {
    unique_packages: number;
    depth: number;
    max_fan_out: number;
    shared_dependencies: number;
    cyclic: boolean;
  };
  aggregate: number | null;
  category?: string;
  direct_scores: Record<string, number>;
  exposure_scores: Record<string, number>;
  truncated?: boolean;
};
export type Status = {
  id: string;
  package: string;
  version: string;
  status: string;
  pending: number;
  running: number;
  completed: number;
  dead_lettered: number;
  analysis: string;
};
export type Node = { name: string; version: string; ecosystem: string };
export type Edge = {
  from_name: string;
  from_version: string;
  to_name: string;
  to_version: string;
  declared_range: string;
  kind: string;
};
export type Graph = {
  nodes: Node[];
  edges: Edge[];
  unresolved: { name: string; declared_range: string; reason: string }[];
  truncated: boolean;
  total_nodes: number;
  total_edges: number;
};
export const key = (n: Node) => `${n.name}@${n.version}`;
export async function get<T>(path: string, init?: RequestInit): Promise<T> {
  const response = await fetch(path, init);
  if (response.status === 204) return undefined as T;
  const body = await response.json();
  if (!response.ok)
    throw new Error(
      body.error?.message || `Request failed (${response.status})`,
    );
  return body as T;
}
