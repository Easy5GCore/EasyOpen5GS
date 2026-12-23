// The Records tab: the zone editor (your own records and overrides, in the
// core draft: Save, Review & deploy), then every zone and record this core
// publishes to EasyDNS (GET /link/dns), each record with the rule that made
// it and the plan field it comes from, and EasyDNS's own view of this core
// as its source. Generated records are read-only: they follow the plan.
import { useMemo, useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { ChevronDown, ChevronRight, FileText } from "lucide-react";
import { api, unwrap } from "@/lib/api";
import type { EasyDNSStatus } from "@/lib/easydns";
import {
  filterRecords,
  purposeInfo,
  ruleCounts,
  ruleInfo,
  scopes,
  sourceState,
  syncState,
  checkLabel,
  ueDNSText,
  type DNSZone,
} from "@/lib/dnspage";
import type { Schemas } from "@/lib/api";

type DNSManifest = Schemas["LinkDNSManifest"];
import { fmtTime } from "@/lib/utils";
import { Badge, Card, CardHeader, Empty, ErrorBox, Input, Spinner, Table, Td, Th, Tip } from "@/components/ui";
import { ZoneEditor } from "@/components/dns/ZoneEditor";

function Stat({ label, value, tone }: { label: string; value: React.ReactNode; tone?: string }) {
  return (
    <div className="min-w-0">
      <div className="label-caps">{label}</div>
      <div className={tone ? `text-sm font-medium ${tone}` : "text-sm font-medium text-fg"}>{value}</div>
    </div>
  );
}

/** EasyDNS's view of this core as its source (GET /easydns source). */
function SourceCard({ status, revision }: { status?: EasyDNSStatus; revision?: number }) {
  const src = status?.source;
  if (!status?.adopted || !src) return null;
  const st = sourceState(src.state);
  const behind = revision !== undefined && src.accepted_revision !== undefined && src.accepted_revision < revision;
  return (
    <Card>
      <CardHeader
        title={
          <span className="flex items-center gap-2">
            Source Link <Badge tone={st.tone}>{st.title}</Badge>
          </span>
        }
        description={st.explain || "EasyDNS's view of this core as the source of the records below."}
      />
      <div className="grid grid-cols-2 gap-4 px-4 py-3 sm:grid-cols-5">
        <Stat label="Published Revision" value={revision ?? "None"} />
        <Stat
          label="Accepted Revision"
          value={src.accepted_revision ?? "None"}
          tone={behind ? "text-warn" : undefined}
        />
        <Stat label="Zones" value={src.zones ?? 0} />
        <Stat label="Records" value={src.records ?? 0} />
        <Stat label="Conflicts" value={src.conflicts ?? 0} tone={src.conflicts ? "text-err" : undefined} />
      </div>
      {status?.sync && <LastChange sync={status.sync} />}
      {(src.held || src.last_error || behind) && (
        <div className="space-y-1 border-t border-line px-4 py-2.5 text-sm">
          {src.held && <p className="text-warn">Held: {src.held_reason || "EasyDNS holds this core's records back."}</p>}
          {behind && <p className="text-fg-muted">EasyDNS has not taken the latest revision yet: it reads the manifest every few seconds.</p>}
          {src.last_error && <p className="text-err">Last Error: {src.last_error}</p>}
        </div>
      )}
    </Card>
  );
}

/** The check after the last DNS manifest change (Status.sync). */
function LastChange({ sync }: { sync: NonNullable<EasyDNSStatus["sync"]> }) {
  const st = syncState(sync.state);
  const bad = (sync.checks ?? []).filter((c) => !c.ok);
  return (
    <div className="space-y-1 border-t border-line px-4 py-2.5 text-sm">
      <div className="flex flex-wrap items-center gap-2">
        <span className="label-caps">Last Change</span>
        <Tip content={st.explain}>
          <span>
            <Badge tone={st.tone}>{st.title}</Badge>
          </span>
        </Tip>
        <span className="flex flex-wrap gap-x-4 text-fg-muted">
          <span>Revision: {sync.revision}</span>
          {sync.accepted_in !== undefined && <span>Taken In: {Math.round(sync.accepted_in)} s</span>}
          <span>Changed Records: {(sync.changed ?? []).length}</span>
          <span>Checked: {fmtTime(sync.started_at)}</span>
        </span>
      </div>
      {bad.map((c, i) => (
        <p key={i} className="text-err">
          {checkLabel(c.name)}: {c.detail}
        </p>
      ))}
    </div>
  );
}

function ZoneCard({ zone, filter }: { zone: DNSZone; filter: string }) {
  const [open, setOpen] = useState(false);
  const p = purposeInfo(zone.purpose);
  const recs = filterRecords(zone.records ?? [], filter);
  const shown = open || !!filter.trim();
  if (filter.trim() && recs.length === 0) return null;
  return (
    <Card>
      <button
        type="button"
        className="flex w-full items-start gap-2 px-4 py-2.5 text-left"
        onClick={() => setOpen(!open)}
        aria-expanded={shown}
      >
        {shown ? <ChevronDown className="mt-0.5 size-4 shrink-0" /> : <ChevronRight className="mt-0.5 size-4 shrink-0" />}
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-2">
            <span className="font-mono text-sm font-medium text-fg">{zone.name}</span>
            <Tip content={p.explain}>
              <span>
                <Badge tone="accent">{p.title}</Badge>
              </span>
            </Tip>
            <span className="text-xs text-fg-muted">
              Records: {zone.records?.length ?? 0} TTL: {zone.ttl}s Serial: {zone.soa?.serial}
            </span>
          </div>
          <div className="mt-1 flex flex-wrap gap-1.5">
            {ruleCounts(zone).map((c) => (
              <Badge key={c.rule}>
                {ruleInfo(c.rule).title}: {c.count}
              </Badge>
            ))}
          </div>
        </div>
      </button>
      {shown && (
        <Table className="table-fixed">
          <colgroup>
            <col className="w-[30%]" />
            <col className="w-[4.5rem]" />
            <col className="w-[4rem]" />
            <col className="w-[22%]" />
            <col />
            <col className="w-[7.5rem]" />
          </colgroup>
          <thead>
            <tr>
              <Th>Name</Th>
              <Th>Type</Th>
              <Th>TTL</Th>
              <Th>Data</Th>
              <Th>Generated From</Th>
              <Th>Scope</Th>
            </tr>
          </thead>
          <tbody>
            {recs.map((r, i) => {
              const ri = ruleInfo(r.rule);
              const sc = scopes[r.scope] ?? scopes.global;
              return (
                <tr key={`${r.name}-${r.type}-${r.rdata}-${i}`}>
                  <Td className="font-mono text-xs break-all">{r.name}</Td>
                  <Td>
                    <Badge>{r.type}</Badge>
                  </Td>
                  <Td className="tabular-nums">{r.ttl}</Td>
                  <Td className="font-mono text-xs break-all">{r.rdata}</Td>
                  <Td>
                    <Tip content={ri.explain}>
                      <span className="text-sm">
                        <span className="font-medium">{ri.title}:</span> <span className="text-fg-muted">{r.reason}</span>
                      </span>
                    </Tip>
                  </Td>
                  <Td>
                    <Tip content={sc.explain}>
                      <span>
                        <Badge tone={sc.tone}>{sc.title}</Badge>
                      </span>
                    </Tip>
                  </Td>
                </tr>
              );
            })}
          </tbody>
        </Table>
      )}
    </Card>
  );
}

export function RecordsTab({ status }: { status?: EasyDNSStatus }) {
  const [filter, setFilter] = useState("");
  const [editStep, setEditStep] = useState<string>("edit");
  const q = useQuery({
    queryKey: ["link-dns"],
    queryFn: () => unwrap(api.GET("/link/dns", { params: { query: {} } })),
    refetchInterval: 15_000,
  });
  const m = q.data;
  const zones = useMemo(() => m?.zones ?? [], [m]);
  if (q.isLoading) return <Spinner />;
  if (q.error) return <ErrorBox error={q.error} />;
  const editing = editStep === "edit";
  return (
    <div className="space-y-4">
      {editing && <SourceCard status={status} revision={m?.revision} />}
      <ZoneEditor onStep={setEditStep} />
      {editing && <PublishedRecords m={m} zones={zones} filter={filter} setFilter={setFilter} />}
    </div>
  );
}

function PublishedRecords({
  m,
  zones,
  filter,
  setFilter,
}: {
  m?: DNSManifest;
  zones: DNSZone[];
  filter: string;
  setFilter: (v: string) => void;
}) {
  return (
    <>
      <Card>
        <CardHeader
          title="Published Records"
          description={
            <>
              Every zone and record this core publishes to EasyDNS, from the plan in force: the generated ones are read-only (change the core
              plan, Network, Data Networks, IMS & Voice, and they follow its next deployment); yours are edited above.
              {m?.generated_at && !m.generated_at.startsWith("0001") && <> Generated: {fmtTime(m.generated_at)}.</>}
            </>
          }
          actions={
            <Input
              className="h-7 w-56 text-xs"
              placeholder="Filter: name, address, rule"
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
              aria-label="Filter records"
            />
          }
        />
        <div className="grid grid-cols-2 gap-4 px-4 py-3 sm:grid-cols-4">
          <Stat label="Revision" value={m?.revision ?? "None"} />
          <Stat label="Deployed" value={m?.deployed ? "Yes" : "No"} tone={m?.deployed ? "text-ok" : "text-warn"} />
          <Stat label="DNS Mode" value={m?.dns?.mode === "easydns" ? "EasyDNS" : "Core BIND (Local)"} />
          <Stat label="UE DNS" value={<span className="font-mono text-xs">{ueDNSText(m?.dns?.recursion?.ue_dns)}</span>} />
        </div>
      </Card>
      {zones.length === 0 ? (
        <Card>
          <Empty icon={<FileText className="size-6" />} title="No Records Yet">
            The core publishes its records after its first deployment.
          </Empty>
        </Card>
      ) : (
        zones.map((z) => <ZoneCard key={z.name} zone={z} filter={filter} />)
      )}
      {(m?.dns?.delegations ?? []).length > 0 && (
        <Card>
          <CardHeader
            title="Delegations"
            description="Subdomains this core hands to another name server (the IMS zones to EasyIMS's DNS): EasyDNS answers them with a referral or forwards them."
          />
          <Table>
            <thead>
              <tr>
                <Th>Zone</Th>
                <Th>Parent</Th>
                <Th>Name Servers</Th>
                <Th>Method</Th>
              </tr>
            </thead>
            <tbody>
              {m!.dns.delegations!.map((d) => (
                <tr key={d.zone}>
                  <Td className="font-mono text-xs">{d.zone}</Td>
                  <Td className="font-mono text-xs">{d.parent}</Td>
                  <Td className="font-mono text-xs">{(d.ns ?? []).map((n) => `${n.name} ${n.address}`).join(", ")}</Td>
                  <Td>{d.method}</Td>
                </tr>
              ))}
            </tbody>
          </Table>
        </Card>
      )}
    </>
  );
}
