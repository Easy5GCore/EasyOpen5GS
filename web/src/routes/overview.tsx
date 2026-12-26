import { Link } from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";
import {
  ArrowRight,
  CheckCircle2,
  FileCog,
  Gauge,
  Globe,
  ListChecks,
  Network,
  RadioTower,
} from "lucide-react";
import { api, unwrap } from "@/lib/api";
import { useLiveQuery } from "@/lib/live";
import { useCan } from "@/lib/auth";
import { actorLabel } from "@/lib/labels";
import { cn, fmtBytes, fmtDuration, fmtRelative } from "@/lib/utils";
import { Page } from "@/components/layout/AppShell";
import {
  Badge,
  Button,
  Card,
  CardHeader,
  Empty,
  ErrorBox,
  PageHeader,
} from "@/components/ui";
import { jobStatusLabel, jobTone } from "@/components/config/JobProgress";
import { OSUpdatesBanner } from "@/components/system/OSUpdates";
import { AccessCard } from "@/components/overview/AccessCard";
import { Domains } from "@/components/overview/Domains";
import { Functions } from "@/components/overview/Functions";
import { Kpis } from "@/components/overview/Kpis";
import { useCoreOverview } from "@/components/overview/data";
import { Cell, Meter, N, Split, SplitCard, drill } from "@/components/overview/parts";
import { withBase } from "@/lib/base";

export function OverviewPage() {
  const q = useCoreOverview();
  const o = q.data;
  return (
    <Page>
      <PageHeader
        icon={<Gauge className="size-4.5" />}
        title="Overview"
        description="The 4G/5G core at a glance: base stations, phones and sessions, the user plane, routing, and the last 24 hours."
      />
      <ErrorBox error={q.error} className="mb-4" />
      <OSUpdatesBanner />
      {o && !o.status.deployed ? (
        <SetupHero />
      ) : (
        <>
          <Kpis o={o} />
          {o ? (
            <>
              <AccessCard o={o} />
              <Domains o={o} />
              <Functions o={o} />
            </>
          ) : (
            !q.error && <div className="panel mb-4 h-[420px] animate-pulse bg-surface-2/60" />
          )}
          <HostCard />
          <Recent />
        </>
      )}
    </Page>
  );
}

/** HostCard is the host's load, memory, uptime and disk (GET /system). */
function HostCard() {
  const can = useCan();
  const sys = useLiveQuery({
    topic: "status:system", queryKey: ["system"],
    queryFn: () => unwrap(api.GET("/system")),
    enabled: can("system.read"),
  });
  if (!can("system.read")) return null;
  const h = sys.data?.host;
  const memUsed = h ? h.mem_total - h.mem_available : 0;
  const disk = h?.disks?.[0];
  return (
    <SplitCard
      className="mb-4"
      icon={<Gauge />}
      title="Host"
      link={
        <Link to="/system" className={drill}>
          System
        </Link>
      }
    >
      <Split className="grid-cols-2 xl:grid-cols-4">
        <Cell
          label="Load"
          value={h ? h.load1.toFixed(2) : "—"}
          muted={!h}
          sub={
            h ? (
              <>
                <N>{h.cpus}</N> CPUs · {h.load5.toFixed(2)} / {h.load15.toFixed(2)}
              </>
            ) : undefined
          }
          tip="The host's load average over 1 minute (big number), then 5 and 15 minutes, and its CPU count: a load near the CPU count is a fully busy host. The UPF forwards user data in software, so heavy traffic shows here."
        />
        <Cell
          label="Memory"
          value={h ? fmtBytes(memUsed) : "—"}
          muted={!h}
          sub={
            h ? (
              <div className="mt-1.5">
                <Meter value={memUsed} max={h.mem_total} />
              </div>
            ) : undefined
          }
          to={h ? <span className="text-[12px] text-fg-muted">of {fmtBytes(h.mem_total)}</span> : undefined}
          tip="Memory in use (total less what the kernel reports as available)."
        />
        <Cell
          label="Uptime"
          value={h ? fmtDuration(h.uptime_seconds) : "—"}
          muted={!h}
          sub={h ? h.kernel : undefined}
          tip="How long the host has been up since its last boot, and its kernel."
        />
        <Cell
          label="Disk"
          value={disk ? fmtBytes(disk.total - disk.free) : "—"}
          muted={!disk}
          sub={
            disk ? (
              <div className="mt-1.5">
                <Meter value={disk.total - disk.free} max={disk.total} />
              </div>
            ) : (
              "not reported"
            )
          }
          to={disk ? <span className="text-[12px] text-fg-muted">of {fmtBytes(disk.total)} on {disk.mount}</span> : undefined}
          tip="Space used on the file system holding / (MongoDB, the logs and Prometheus's data live here unless they have their own)."
        />
      </Split>
    </SplitCard>
  );
}

/** Recent is the latest jobs and configuration changes. */
function Recent() {
  const can = useCan();
  const jobs = useLiveQuery({
    topic: "status:jobs", mode: "invalidate", queryKey: ["jobs", "recent"],
    queryFn: () => unwrap(api.GET("/jobs", { params: { query: { limit: 8 } } })),
    enabled: can("jobs.read"),
  });
  const changes = useQuery({
    queryKey: ["changes", "recent"],
    queryFn: () => unwrap(api.GET("/config/changes", { params: { query: { limit: 8 } } })),
    enabled: can("config.read"),
  });
  return (
    <div className="grid items-start gap-4 xl:grid-cols-2">
      {can("jobs.read") && (
        <Card>
          <CardHeader
            title="Recent jobs"
            actions={
              <Link to="/jobs" className="text-[12.5px] text-accent hover:underline">
                All jobs
              </Link>
            }
          />
          <ul className="divide-y divide-line/70">
            {(jobs.data ?? []).map((j) => (
              <li key={j.id}>
                <Link
                  to="/jobs/$id"
                  params={{ id: String(j.id) }}
                  className="flex items-center gap-3 px-4 py-2 hover:bg-surface-2/60"
                >
                  <ListChecks className="size-3.5 shrink-0 text-fg-subtle" />
                  <span className="min-w-0 flex-1 truncate text-[13px]">{j.title}</span>
                  <Badge tone={jobTone(j.status)}>{jobStatusLabel[j.status] ?? j.status}</Badge>
                  <span className="w-16 shrink-0 text-right text-[11.5px] text-fg-subtle">{fmtRelative(j.created_at)}</span>
                </Link>
              </li>
            ))}
            {jobs.data?.length === 0 && <Empty title="No jobs yet" />}
          </ul>
        </Card>
      )}
      {can("config.read") && (
        <Card>
          <CardHeader title="Configuration changes" />
          <ul className="divide-y divide-line/70">
            {(changes.data ?? []).map((ch) => (
              <li key={ch.id} className="flex items-center gap-3 px-4 py-2">
                <FileCog className="size-3.5 shrink-0 text-fg-subtle" />
                <Link
                  to="/config/$component"
                  params={{ component: ch.component }}
                  className="shrink-0 text-[13px] hover:text-accent"
                >
                  {ch.component}
                </Link>
                <span className="min-w-0 flex-1 truncate text-[12px] text-fg-muted">
                  {[actorLabel(ch.author_name), ch.reason].filter(Boolean).join(" · ")}
                </span>
                <Badge tone={ch.status === "applied" || ch.status === "deployed" ? "ok" : "err"}>
                  {ch.status.replace("_", " ")}
                </Badge>
                <span className="w-16 shrink-0 text-right text-[11.5px] text-fg-subtle">{fmtRelative(ch.created_at)}</span>
              </li>
            ))}
            {changes.data?.length === 0 && <Empty title="No changes applied yet" />}
          </ul>
        </Card>
      )}
    </div>
  );
}

function SetupHero() {
  const can = useCan();
  const steps = [
    { icon: <RadioTower />, title: "Core", text: "4G, 5G or both, and your PLMN" },
    { icon: <Network />, title: "Networking", text: "Where base stations connect" },
    { icon: <Globe />, title: "Data networks", text: "Phone address pools and DNS" },
    { icon: <CheckCircle2 />, title: "Review & deploy", text: "See every change, then go" },
  ];
  return (
    <Card className="overflow-hidden">
      <div className="flex flex-col items-center gap-3 px-6 pt-10 pb-6 text-center">
        <img src={withBase("/logo.svg")} alt="" className="size-16" />
        <h2 className="text-xl font-semibold text-fg">Set up your core</h2>
        <p className="max-w-xl text-sm text-fg-muted">
          No core is deployed on this host yet. The setup walks you through
          four short steps; the defaults give a working 4G + 5G core on this
          host's own address, so you can go straight through and deploy.
        </p>
        {can("config.read") && (
          <Link to="/core" className="mt-2">
            <Button variant="primary">
              Set up the core <ArrowRight className="size-4" />
            </Button>
          </Link>
        )}
      </div>
      <ol className="grid border-t border-line sm:grid-cols-2 lg:grid-cols-4">
        {steps.map((x, i) => (
          <li
            key={x.title}
            className={cn(
              "flex items-start gap-3 px-5 py-4",
              i > 0 && "border-t border-line sm:border-t-0 lg:border-l",
              i === 2 && "sm:border-t lg:border-t-0",
              i === 3 && "sm:border-t sm:border-l lg:border-t-0",
              i === 1 && "sm:border-l",
            )}
          >
            <span className="grid size-8 shrink-0 place-items-center rounded-md bg-accent-soft text-accent [&>svg]:size-4">
              {x.icon}
            </span>
            <span className="min-w-0">
              <span className="block text-[13px] font-semibold">
                {i + 1}. {x.title}
              </span>
              <span className="block text-[12.5px] text-fg-muted">{x.text}</span>
            </span>
          </li>
        ))}
      </ol>
    </Card>
  );
}
