import { useMemo } from "react";
import { Graph, key } from "./types";
export function GraphView({
  graph,
  root,
  path,
  onSelect,
}: {
  graph: Graph;
  root: string;
  path: string[];
  onSelect: (key: string) => void;
}) {
  const layout = useMemo(() => {
    const depth = new Map([[root, 0]]);
    const queue = [root];
    while (queue.length) {
      const from = queue.shift()!;
      for (const edge of graph.edges) {
        const to = `${edge.to_name}@${edge.to_version}`;
        if (
          `${edge.from_name}@${edge.from_version}` === from &&
          !depth.has(to)
        ) {
          depth.set(to, Math.min(8, (depth.get(from) || 0) + 1));
          queue.push(to);
        }
      }
    }
    const counts = new Map<number, number>();
    const points = new Map<string, { x: number; y: number }>();
    for (const node of graph.nodes) {
      const column = depth.get(key(node)) ?? 0;
      const row = counts.get(column) || 0;
      counts.set(column, row + 1);
      points.set(key(node), { x: column * 240 + 110, y: row * 60 + 45 });
    }
    return {
      points,
      width: Math.max(700, (Math.max(0, ...depth.values()) + 1) * 240),
      height: Math.max(220, ...[...counts.values()].map((n) => n * 60 + 30)),
    };
  }, [graph, root]);
  const highlighted = new Set(path);
  return (
    <div className="graph-scroll">
      <svg
        aria-label="Dependency graph"
        role="img"
        width={layout.width}
        height={layout.height}
      >
        {graph.edges.map((e, i) => {
          const a = `${e.from_name}@${e.from_version}`,
            b = `${e.to_name}@${e.to_version}`,
            from = layout.points.get(a),
            to = layout.points.get(b);
          return from && to ? (
            <path
              key={i}
              className={
                highlighted.has(a) && highlighted.has(b)
                  ? "edge active"
                  : "edge"
              }
              d={`M${from.x + 80},${from.y} C${from.x + 130},${from.y} ${to.x - 130},${to.y} ${to.x - 80},${to.y}`}
            />
          ) : null;
        })}
        {graph.nodes.map((n) => {
          const k = key(n),
            p = layout.points.get(k)!;
          return (
            <g
              key={k}
              role="button"
              tabIndex={0}
              aria-label={`Inspect ${k}`}
              onClick={() => onSelect(k)}
              onKeyDown={(e) => {
                if (e.key === "Enter" || e.key === " ") {
                  e.preventDefault();
                  onSelect(k);
                }
              }}
              className={highlighted.has(k) ? "node active" : "node"}
            >
              <rect x={p.x - 85} y={p.y - 19} width="170" height="38" rx="7" />
              <text x={p.x} y={p.y + 4} textAnchor="middle">
                {k.length > 24 ? k.slice(0, 22) + "…" : k}
              </text>
              <title>{k}</title>
            </g>
          );
        })}
      </svg>
      {graph.truncated && (
        <p className="notice">
          Showing a bounded subgraph of {graph.total_nodes} nodes and{" "}
          {graph.total_edges} edges. Affected paths may extend beyond this view.
        </p>
      )}
    </div>
  );
}
