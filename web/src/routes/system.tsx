import { useEffect, useState, type ReactNode } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link, useNavigate, useSearch } from "@tanstack/react-router";
import { Download, Settings2, ShieldCheck, Upload } from "lucide-react";
import { api, unwrap, type Schemas } from "@/lib/api";
import { useCan } from "@/lib/auth";
import { fmtBytes, fmtDuration, fmtTime } from "@/lib/utils";
import { Page } from "@/components/layout/AppShell";
import { OSUpdatesCard } from "@/components/system/OSUpdates";
import { OSSettingsTab } from "@/components/system/OSSettings";
import { BackupTab } from "@/components/backup/FullBackups";
import { CpuNumaTab } from "@/components/system/CpuMap";
import { DiagnosticsTab } from "@/components/system/DiagnosticsTab";
import { SystemTabStack } from "@/components/system/SystemTabStack";
import { PageDrafts, useDraftSection } from "@/components/layout/PageDrafts";
import { AuditHistoryButton } from "@/components/history/AuditHistory";
import { describeSystemChange, systemHistoryGroups } from "@/lib/systemhistory";
import {
  Badge,
  Button,
  Callout,
  Card,
  CardHeader,
  ErrorBox,
  Field,
  Input,
  PageHeader,
  Segmented,
  Spinner,
  Table,
  Td,
  Textarea,
  Th,
} from "@/components/ui";
import { validateSystemSearch, type SystemTab } from "@/lib/routesearch";
import { withBase } from "@/lib/base";

// The tabs and their URL validator live in lib/routesearch (the router
// checks ?tab= before this page loads).
type Tab = SystemTab;
export { validateSystemSearch };
function HostTab({ write }: { write: boolean }) {
  const qc = useQueryClient();
  const q = useQuery({
    queryKey: ["host-time"],
    queryFn: () => unwrap(api.GET("/system/time")),
  });
  const sys = useQuery({
    queryKey: ["system"],
    queryFn: () => unwrap(api.GET("/system")),
  });
  const [hostname, setHostname] = useState("");
  useEffect(() => {
    if (q.data) setHostname(q.data.state.hostname);
  }, [q.data]);
  const save = useMutation({
    mutationFn: (b: { hostname?: string }) =>
      unwrap(api.PUT("/system/host", { body: b })),
    onSuccess: (d) => {
      qc.setQueryData(["host-time"], d);
      void qc.invalidateQueries({ queryKey: ["system"] });
    },
  });
  const saved = q.data?.state.hostname;
  // Saved from the page's bottom bar.
  useDraftSection(
    "hostname",
    saved !== undefined
      ? {
          title: "Hostname",
          dirty: hostname.trim() !== saved,
          problem: hostname.trim() ? undefined : "Enter a hostname.",
          saving: save.isPending,
          save: () => save.mutateAsync({ hostname: hostname.trim() }),
          discard: () => setHostname(saved),
        }
      : undefined,
  );
  if (!q.data) return q.error ? <ErrorBox error={q.error} /> : <Spinner />;
  const h = sys.data?.host;
  const facts: [string, ReactNode][] = [
    ["Operating system", h?.os ?? "—"],
    ["Kernel", h ? <span className="mono">{h.kernel}</span> : "—"],
    ["Processors and memory", h ? `${h.cpus} CPUs · ${fmtBytes(h.mem_total)}` : "—"],
    ["Uptime", h ? `${fmtDuration(h.uptime_seconds)} (since the last boot)` : "—"],
    [
      "Time and timezone",
      <>
        {q.data.state.timezone} · {q.data.state.synchronized ? "synchronised" : "not synchronised"} ·{" "}
        <Link to="/config/$component" params={{ component: "chrony" }} className="text-accent hover:underline">
          set on the Chrony page
        </Link>
      </>,
    ],
  ];
  return (
    <SystemTabStack>
      <Card>
        <CardHeader
          title="Hostname"
          description="The host's own name, shown in the header and in logs. It isn't the core's realm: the network functions are named under 3gppnetwork.org by the core's DNS."
        />
        <div className="px-4 py-4">
          <Field
            label="Hostname"
            hint="Ubuntu's 127.0.1.1 line in /etc/hosts follows it. Save, in the bar below, sets it at once."
          >
            <Input
              className="mono"
              value={hostname}
              disabled={!write}
              onChange={(e) => setHostname(e.target.value)}
            />
          </Field>
        </div>
        <ErrorBox error={save.error} className="mx-4 mb-4" />
      </Card>
      <Card>
        <CardHeader title="This host" description="Read from the host agent." />
        <dl className="divide-y divide-line/70">
          {facts.map(([k, v]) => (
            <div key={k} className="grid grid-cols-[12rem_1fr] gap-3 px-4 py-2 text-[13px]">
              <dt className="text-fg-muted">{k}</dt>
              <dd className="min-w-0">{v}</dd>
            </div>
          ))}
        </dl>
      </Card>
      <OSUpdatesCard />
    </SystemTabStack>
  );
}

function AboutTab() {
  const q = useQuery({
    queryKey: ["system-versions"],
    queryFn: async () => {
      const r = await api.GET("/system/versions");
      // An older API without the endpoint: say so rather than fail.
      if (r.response.status === 404) return null;
      return unwrap(Promise.resolve(r));
    },
    staleTime: 60_000,
  });
  const sys = useQuery({
    queryKey: ["system"],
    queryFn: () => unwrap(api.GET("/system")),
  });
  if (q.data === null)
    return (
      <SystemTabStack>
        <Callout tone="info">
          This EasyOpen5GS ({sys.data?.version ?? "an older version"}) doesn't report the software versions yet; they show here
          after the next update.
        </Callout>
      </SystemTabStack>
    );
  if (!q.data) return q.error ? <ErrorBox error={q.error} /> : <Spinner />;
  const agent = sys.data?.host?.agent_version;
  return (
    <SystemTabStack>
      <Card>
        <CardHeader
          title="Software versions"
          description="EasyOpen5GS and the software it installs and configures, as dpkg has them (a core built from source, from its build stamp). Updates come with the operating system's packages and EasyOpen5GS releases."
        />
        {q.data.error && (
          <Callout tone="warn" className="mx-4 mb-3">
            {q.data.error}
          </Callout>
        )}
        <Table>
          <thead>
            <tr>
              <Th>Software</Th>
              <Th>Version</Th>
              <Th>Used for</Th>
            </tr>
          </thead>
          <tbody>
            <tr>
              <Td className="font-medium">EasyOpen5GS</Td>
              <Td className="mono text-[12.5px]">{q.data.easyopen5gs}</Td>
              <Td className="text-[12.5px] text-fg-muted">
                this GUI and API{agent ? ` · host agent ${agent}` : ""}
              </Td>
            </tr>
            {q.data.software.map((sw) => (
              <tr key={sw.key}>
                <Td className="font-medium">{sw.title}</Td>
                <Td className="mono text-[12.5px]">
                  {sw.installed ? sw.version : <span className="text-fg-subtle">not installed</span>}
                </Td>
                <Td className="text-[12.5px] text-fg-muted">
                  {sw.role} <span className="mono text-fg-subtle">({sw.package})</span>
                </Td>
              </tr>
            ))}
          </tbody>
        </Table>
      </Card>
    </SystemTabStack>
  );
}

function CertCard({
  title,
  c,
  actions,
}: {
  title: string;
  c: Schemas["CertInfo"];
  actions?: React.ReactNode;
}) {
  const days = Math.floor(
    (new Date(c.not_after).getTime() - Date.now()) / 86_400_000,
  );
  return (
    <Card>
      <CardHeader title={title} actions={actions} />
      <dl className="grid gap-x-6 gap-y-2.5 px-4 py-4 text-[13px] sm:grid-cols-2">
        <div>
          <dt className="text-fg-muted">Subject</dt>
          <dd className="mono text-[12.5px]">{c.subject}</dd>
        </div>
        <div>
          <dt className="text-fg-muted">Issuer</dt>
          <dd className="mono text-[12.5px]">{c.issuer}</dd>
        </div>
        {(c.dns_names.length > 0 || c.ips.length > 0) && (
          <div className="sm:col-span-2">
            <dt className="text-fg-muted">Names</dt>
            <dd className="mono text-[12.5px]">
              {[...c.dns_names, ...c.ips].join(", ")}
            </dd>
          </div>
        )}
        <div>
          <dt className="text-fg-muted">Valid until</dt>
          <dd className={days < 30 ? "text-warn" : ""}>
            {fmtTime(c.not_after)} ({days} days)
          </dd>
        </div>
        <div>
          <dt className="text-fg-muted">Source</dt>
          <dd>
            <Badge tone={c.source === "self-signed" ? "warn" : "ok"}>
              {c.source === "internal-ca" ? "appliance CA" : c.source}
            </Badge>
          </dd>
        </div>
        <div className="sm:col-span-2">
          <dt className="text-fg-muted">SHA-256 fingerprint</dt>
          <dd className="mono break-all text-[11.5px]">{c.fingerprint}</dd>
        </div>
      </dl>
    </Card>
  );
}

function TLSTab({ write }: { write: boolean }) {
  const qc = useQueryClient();
  const q = useQuery({
    queryKey: ["tls"],
    queryFn: () => unwrap(api.GET("/system/tls")),
  });
  const [names, setNames] = useState("");
  const [ips, setIPs] = useState("");
  const [cert, setCert] = useState("");
  const [key, setKey] = useState("");
  useEffect(() => {
    if (q.data && !names && !ips) {
      const c = q.data.certificate;
      setNames(
        (c.source === "internal-ca"
          ? c.dns_names
          : q.data.suggested_names
        ).join("\n"),
      );
      setIPs(
        (c.source === "internal-ca" ? c.ips : q.data.suggested_ips).join("\n"),
      );
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [q.data]);
  const done = (d: Schemas["TLSState"]) => qc.setQueryData(["tls"], d);
  const issue = useMutation({
    mutationFn: () =>
      unwrap(
        api.POST("/system/tls/issue", {
          body: {
            dns_names: names.split(/\s+/).filter(Boolean),
            ips: ips.split(/\s+/).filter(Boolean),
          },
        }),
      ),
    onSuccess: done,
  });
  const upload = useMutation({
    mutationFn: () =>
      unwrap(api.PUT("/system/tls", { body: { certificate: cert, key } })),
    onSuccess: (d) => {
      setKey("");
      setCert("");
      done(d);
    },
  });
  if (!q.data) return q.error ? <ErrorBox error={q.error} /> : <Spinner />;
  const d = q.data;
  return (
    <SystemTabStack>
      <div className="space-y-5">
        <CertCard
          title="Certificate the GUI is served with"
          c={d.certificate}
        />
        <CertCard
          title="Appliance CA"
          c={d.ca}
          actions={
            <a href={withBase("/api/v1/system/tls/ca.pem")} download>
              <Button size="sm">
                <Download className="size-3.5" /> Download CA
              </Button>
            </a>
          }
        />
        <Callout tone="info">
          Install the appliance CA as trusted in your browser or OS once;
          certificates it issues are then trusted without warnings, and EasyOpen5GS
          renews them before they expire.
        </Callout>
      </div>
      {write && (
        <div className="space-y-5">
          <Card>
            <CardHeader
              title="Issue from the appliance CA"
              description="Names and addresses you reach the GUI by, one per line. Served immediately; no restart."
            />
            <div className="grid gap-4 px-4 py-4 sm:grid-cols-2">
              <Field label="DNS names">
                <Textarea
                  className="mono"
                  rows={4}
                  value={names}
                  onChange={(e) => setNames(e.target.value)}
                />
              </Field>
              <Field label="IP addresses">
                <Textarea
                  className="mono"
                  rows={4}
                  value={ips}
                  onChange={(e) => setIPs(e.target.value)}
                />
              </Field>
              <div className="sm:col-span-2">
                <ErrorBox error={issue.error} />
                <div className="flex justify-end">
                  <Button
                    variant="primary"
                    loading={issue.isPending}
                    onClick={() => issue.mutate()}
                  >
                    <ShieldCheck className="size-3.5" /> Issue certificate
                  </Button>
                </div>
              </div>
            </div>
          </Card>
          <Card>
            <CardHeader
              title="Upload your own"
              description="PEM certificate (then any intermediates) and its private key. The key is stored on the host only and never shown again."
            />
            <div className="space-y-4 px-4 py-4">
              <Field label="Certificate chain">
                <Textarea
                  className="mono text-[11.5px]"
                  rows={5}
                  value={cert}
                  onChange={(e) => setCert(e.target.value)}
                  placeholder="-----BEGIN CERTIFICATE-----"
                />
              </Field>
              <Field label="Private key">
                <Textarea
                  className="mono text-[11.5px]"
                  rows={4}
                  value={key}
                  onChange={(e) => setKey(e.target.value)}
                  placeholder="-----BEGIN PRIVATE KEY-----"
                />
              </Field>
              <ErrorBox error={upload.error} />
              <div className="flex justify-end">
                <Button
                  variant="primary"
                  disabled={!cert || !key}
                  loading={upload.isPending}
                  onClick={() => upload.mutate()}
                >
                  <Upload className="size-3.5" /> Install
                </Button>
              </div>
            </div>
          </Card>
        </div>
      )}
    </SystemTabStack>
  );
}

export function SystemPage() {
  const can = useCan();
  const write = can("system.write");
  const search = useSearch({ strict: false }) as { tab?: Tab | "time" };
  const navigate = useNavigate();
  const moved = search.tab === "time";
  useEffect(() => {
    // Host time moved to the Chrony page.
    if (moved) void navigate({ to: "/config/$component", params: { component: "chrony" }, replace: true });
  }, [moved, navigate]);
  // Backup & restore needs backup.full (admin only).
  const backups = can("backup.full");
  // Diagnostics needs diag.run (admin and operator).
  const diag = can("diag.run");
  // High availability has its own page (/ha): the router sends ?tab=ha there.
  const tab: Tab =
    search.tab && search.tab !== "time" && search.tab !== "ha" && (search.tab !== "backup" || backups) && (search.tab !== "diag" || diag)
      ? search.tab
      : "host";
  const setTab = (t: Tab) =>
    void navigate({
      to: "/system",
      search: t === "host" ? {} : { tab: t },
      replace: true,
    });
  return (
    <Page wide>
      <PageHeader
        icon={<Settings2 className="size-4.5" />}
        title="System"
        description="Host settings EasyOpen5GS owns besides the network and time: the hostname, storage, swap, kernel parameters and SSH access, the GUI's certificate, the CPU and NUMA layout of the user plane, diagnostics (ping, traceroute, packet capture, support bundle), backups and restores, and the software versions. Time is set on the Chrony page, interfaces and routing on Network, services on Services."
        actions={
          <AuditHistoryButton
            title="System history"
            description="Every change made on this page, newest first, from the audit log: who changed the hostname, the GUI's certificate, the backup schedules, targets and settings, and who started a restore. These settings keep no earlier versions, so there is nothing to roll back to here; change them again on their tab."
            groups={systemHistoryGroups}
            initial={tab}
            describe={describeSystemChange}
          />
        }
      />
      <div className="mb-4 flex justify-center">
        <Segmented
          value={tab}
          onChange={setTab}
          options={[
            { value: "host", label: "Host" },
            { value: "os", label: "Operating system" },
            { value: "tls", label: "Certificate" },
            { value: "cpu", label: "CPU & NUMA" },
            ...(diag ? [{ value: "diag" as const, label: "Diagnostics" }] : []),
            ...(backups
              ? [{ value: "backup" as const, label: "Backup & restore" }]
              : []),
            { value: "about", label: "About" },
          ]}
        />
      </div>
      {tab === "host" && (
        <PageDrafts writable={write}>
          <HostTab write={write} />
        </PageDrafts>
      )}
      {tab === "os" && (
        <PageDrafts writable={write}>
          <OSSettingsTab write={write} />
        </PageDrafts>
      )}
      {tab === "tls" && <TLSTab write={write} />}
      {tab === "backup" && (
        <PageDrafts writable={backups}>
          <BackupTab />
        </PageDrafts>
      )}
      {tab === "cpu" && <CpuNumaTab />}
      {tab === "diag" && <DiagnosticsTab />}
      {tab === "about" && <AboutTab />}
    </Page>
  );
}
