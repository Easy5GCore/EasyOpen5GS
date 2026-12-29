import { useNavigate, useSearch } from "@tanstack/react-router";
import { ExternalLink, LineChart, RefreshCw } from "lucide-react";
import { SectionLayout } from "@/components/layout/SectionLayout";
import type { SectionItem } from "@/lib/sectionnav";
import { api, unwrap, type Schemas } from "@/lib/api";
import { useLiveQuery } from "@/lib/live";
import { withBase } from "@/lib/base";
import { useTheme } from "@/lib/theme";
import { cn, fmtRelative } from "@/lib/utils";
import { Page } from "@/components/layout/AppShell";
import {
  Badge,
  Button,
  Callout,
  Card,
  CardHeader,
  Dot,
  ErrorBox,
  PageHeader,
  Spinner,
  Table,
  Td,
  Th,
} from "@/components/ui";
import { validateDashboardsSearch } from "@/lib/routesearch";

type Target = Schemas["ScrapeTarget"];

// The ?board= validator lives in lib/routesearch (the router checks it
// before this page loads).
export { validateDashboardsSearch };

const jobLabel: Record<string, string> = {
  open5gs: "Open5GS",
  node: "Host (node exporter)",
  mongodb: "MongoDB",
  bind: "DNS (BIND)",
  frr: "Routing (FRR)",
  prometheus: "Prometheus",
};

function targetName(t: Target) {
  const base = jobLabel[t.job] ?? t.job;
  return t.role ? `${base} ${t.role.toUpperCase()}` : base;
}

function StatusItem({
  label,
  tone,
  value,
  detail,
  className,
}: {
  label: string;
  tone: "ok" | "warn" | "err" | "neutral";
  value: string;
  detail?: string;
  className?: string;
}) {
  return (
    <div className={cn("min-w-0 border-line px-4 py-3", className)}>
      <div className="text-[11.5px] text-fg-muted">{label}</div>
      <div className="mt-0.5 flex items-center gap-2">
        <Dot tone={tone} />
        <span className="truncate text-[15px] font-semibold">{value}</span>
      </div>
      {detail && (
        <div className="mt-0.5 truncate text-[11.5px] text-fg-muted">
          {detail}
        </div>
      )}
    </div>
  );
}

export function DashboardsPage() {
  const [theme] = useTheme();
  const search = useSearch({ strict: false }) as { board?: string };
  const navigate = useNavigate();
  const q = useLiveQuery({
    topic: "status:observability", queryKey: ["observability"],
    queryFn: () => unwrap(api.GET("/observability")),
  });
  const d = q.data;
  const board =
    d?.dashboards.find((b) => b.uid === search.board) ?? d?.dashboards[0];
  const choose = (uid: string) =>
    void navigate({
      to: "/dashboards",
      search: uid === d?.dashboards[0]?.uid ? {} : { board: uid },
      replace: true,
    });
  const st = d?.status;
  const targets = st?.prometheus.targets ?? [];
  const up = targets.filter((t) => t.health === "up").length;
  const grafanaUp = !!st?.grafana.up;

  const boards: SectionItem[] = (d?.dashboards ?? []).map((b) => ({ id: b.uid, label: b.title.replace(/:.*$/, "") }));

  return (
    <SectionLayout id="dashboards" title="Dashboards" sections={boards} current={board?.uid ?? ""} onSelect={choose}>
    <Page wide>
      <PageHeader
        title="Dashboards"
        icon={<LineChart className="size-4.5" />}
        description="Metrics from every Open5GS network function, the RAN they serve, the user plane, MongoDB, DNS, routing and the host, collected by Prometheus on this server and shown with Grafana."
        actions={
          <>
            <Button onClick={() => q.refetch()} loading={q.isFetching}>
              <RefreshCw className="size-3.5" /> Refresh
            </Button>
            {board && grafanaUp && (
              <a
                href={withBase(board.url)}
                target="_blank"
                rel="noopener"
                className="inline-flex h-8.5 items-center justify-center gap-1.5 rounded-md border border-line bg-surface px-3.5 text-sm font-medium whitespace-nowrap text-fg shadow-xs transition-colors hover:bg-surface-3"
              >
                <ExternalLink className="size-3.5" /> Open in Grafana
              </a>
            )}
          </>
        }
      />
      <ErrorBox error={q.error} />
      {q.isPending && (
        <Card className="flex items-center gap-3 px-4 py-6 text-[13px] text-fg-muted">
          <Spinner /> Asking Prometheus and Grafana…
        </Card>
      )}
      {d && !d.installed && (
        <Callout tone="info" title="Monitoring is not installed">
          This host was installed without Prometheus and Grafana. Run the
          installer again (sudo ./install.sh) to add them; the dashboards are
          provisioned with it.
        </Callout>
      )}
      {d && st && (
        <div className="space-y-4">
          {/* Borders per cell: divide-x leaves a stray edge and no row line in two columns. */}
          <Card className="grid grid-cols-2 lg:grid-cols-4">
            <StatusItem
              className="border-r"
              label="Prometheus"
              tone={st.prometheus.up ? "ok" : "err"}
              value={st.prometheus.up ? "Running" : "Not answering"}
              detail={
                st.prometheus.up
                  ? `version ${st.prometheus.version}`
                  : st.prometheus.error
              }
            />
            <StatusItem
              className="lg:border-r"
              label="Scrape targets"
              tone={
                targets.length === 0
                  ? "neutral"
                  : up === targets.length
                    ? "ok"
                    : "warn"
              }
              value={`${up} of ${targets.length} up`}
              detail={
                st.prometheus.retention
                  ? `samples kept ${st.prometheus.retention}`
                  : undefined
              }
            />
            <StatusItem
              className="border-t border-r lg:border-t-0"
              label="Grafana"
              tone={grafanaUp ? "ok" : "err"}
              value={grafanaUp ? "Running" : "Not answering"}
              detail={
                grafanaUp ? `version ${st.grafana.version}` : st.grafana.error
              }
            />
            <StatusItem
              className="border-t lg:border-t-0"
              label="Your Grafana role"
              tone="neutral"
              value={d.grafana_role || "none"}
              detail={
                d.grafana_role === "Viewer"
                  ? "view only"
                  : "may save copies of dashboards"
              }
            />
          </Card>

          {grafanaUp && board && (
            <Card className="overflow-hidden">
              <div className="flex flex-col items-center gap-1.5 border-b border-line px-3 py-2">
                <span className="max-w-4xl text-center text-xs text-balance text-fg-muted">
                  {board.description}
                </span>
              </div>
              <iframe
                key={`${board.uid}-${theme}`}
                title={board.title}
                src={`${withBase(board.url)}?orgId=1&kiosk&theme=${theme}`}
                className="block h-[calc(100vh-17rem)] min-h-[560px] w-full border-0 bg-bg"
              />
            </Card>
          )}

          <Card>
            <CardHeader
              title="Scrape targets"
              description="Every metrics endpoint Prometheus reads. The Open5GS ones follow the deployed core plan; the exporters listen on 127.0.0.1 only."
            />
            {targets.length === 0 ? (
              <p className="px-4 py-4 text-[13px] text-fg-muted">
                {st.prometheus.up
                  ? "Prometheus has no targets yet."
                  : "Prometheus is not answering."}
              </p>
            ) : (
              <Table>
                <thead>
                  <tr>
                    <Th>Source</Th>
                    <Th>Endpoint</Th>
                    <Th>State</Th>
                    <Th>Last scrape</Th>
                    <Th>Error</Th>
                  </tr>
                </thead>
                <tbody>
                  {targets.map((t) => (
                    <tr key={t.job + t.instance}>
                      <Td>{targetName(t)}</Td>
                      <Td className="mono text-[12.5px]">{t.instance}</Td>
                      <Td>
                        <Badge
                          tone={
                            t.health === "up"
                              ? "ok"
                              : t.health === "down"
                                ? "err"
                                : "neutral"
                          }
                        >
                          {t.health}
                        </Badge>
                      </Td>
                      <Td className="text-[12.5px] text-fg-muted tabular-nums">
                        {t.last_scrape
                          ? `${fmtRelative(t.last_scrape)} · ${t.duration_ms.toFixed(0)} ms`
                          : "—"}
                      </Td>
                      <Td className="text-[12.5px] text-err">
                        {t.last_error || ""}
                      </Td>
                    </tr>
                  ))}
                </tbody>
              </Table>
            )}
          </Card>
        </div>
      )}
    </Page>
    </SectionLayout>
  );
}
