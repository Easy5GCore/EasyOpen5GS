import { Link } from "@tanstack/react-router";

/** The speed test tools under the one "Speed tests" nav item. */
export type SpeedTool = "browser" | "iperf" | "monitor";

const tools: { value: SpeedTool; to: "/speedtests" | "/speedtests/iperf" | "/speedtests/monitor"; label: string; title: string }[] = [
  {
    value: "browser",
    to: "/speedtests",
    label: "Browser test",
    title: "The LibreSpeed page phones open at their gateway address (http://10.45.0.1 for the default pool)",
  },
  {
    value: "iperf",
    to: "/speedtests/iperf",
    label: "iperf3",
    title: "The iperf3 server phones test against, and tests the core runs at a rate you choose",
  },
  {
    value: "monitor",
    to: "/speedtests/monitor",
    label: "Monitor",
    title: "A continuous download or upload with live throughput, latency and jitter, until you stop it",
  },
];

/** SpeedToolSwitch picks the tool; each tool keeps its own tabs below it. */
export function SpeedToolSwitch({ value }: { value: SpeedTool }) {
  return (
    <nav aria-label="Speed test tool" className="mb-4 flex gap-1 border-b border-line">
      {tools.map((t) => (
        <Link
          key={t.value}
          to={t.to}
          title={t.title}
          aria-current={t.value === value ? "page" : undefined}
          className={
            "-mb-px border-b-2 px-3 py-2 text-sm font-medium transition-colors " +
            (t.value === value
              ? "border-accent text-fg"
              : "border-transparent text-fg-muted hover:border-line-strong hover:text-fg")
          }
        >
          {t.label}
        </Link>
      ))}
    </nav>
  );
}
