// The Network tab: the network of the EasyDNS servers this core owns
// (GET /easydns/network). Every node's identity, the shared model's
// summary (interfaces, OSPF on the transits, announced prefixes, BGP,
// static routes), OSPF edited in place on each transit, and the whole
// model in an Advanced JSON editor. Review & Apply runs EasyDNS's own
// preview, then apply and confirm on the active node with the owner token,
// then brings the standby up to date. Node B's network is never pushed: a
// pair keeps one model.
import { BGPCard } from "@/components/dns/BGPCard";
import { lazy, Suspense, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { toast } from "sonner";
import { Braces, Network } from "lucide-react";
import { api, unwrap } from "@/lib/api";
import { useCan } from "@/lib/auth";
import { useDelegate } from "@/components/dns/DelegateNote";
import { roleTone, roleWord } from "@/lib/easydns";
import {
  modelChanged,
  modelText,
  modelTransits,
  netFields,
  netOutcome,
  ospfEditFields,
  parseModel,
  setTransitOSPF,
  type NetPreview,
  type NetworkView,
} from "@/lib/dnspage";
import { useJob } from "@/components/config/JobProgress";
import { fmtTime } from "@/lib/utils";
import {
  Badge,
  Button,
  Callout,
  Card,
  CardHeader,
  Dialog,
  Empty,
  ErrorBox,
  Input,
  PageActionBar,
  Spinner,
  Switch,
  Table,
  Td,
  Th,
  Tip,
} from "@/components/ui";

const CodeEditor = lazy(() => import("@/components/monaco/editors").then((m) => ({ default: m.CodeEditor })));
const DiffViewer = lazy(() => import("@/components/monaco/editors").then((m) => ({ default: m.DiffViewer })));

function H({ k }: { k: string }) {
  const f = netFields[k];
  return (
    <Th>
      <Tip content={f?.explain ?? k}>
        <span>{f?.title ?? k}</span>
      </Tip>
    </Th>
  );
}

function NodesCard({ v }: { v: NetworkView }) {
  return (
    <Card>
      <CardHeader
        title="EasyDNS Nodes"
        description={
          v.pair
            ? "Each node's identity from its own role endpoint. The pair keeps one network model on the active node; each node renders it with its own transit address and loopback (its name server)."
            : "The node's identity from its role endpoint."
        }
      />
      <div className="grid gap-3 p-4 sm:grid-cols-2">
        {(v.nodes ?? []).map((n) => (
          <div key={n.node} className="rounded-md border border-line px-3 py-2.5">
            <div className="flex items-center gap-2">
              <span className="font-medium">{v.pair ? `Node ${n.node.toUpperCase()}` : "EasyDNS"}</span>
              <Badge tone={n.answering ? roleTone(n.role) : "err"}>{n.answering ? roleWord(n.role) : "Not Answering"}</Badge>
              {v.from === n.node && <Badge tone="accent">Model From Here</Badge>}
            </div>
            <dl className="mt-2 grid grid-cols-[auto_1fr] gap-x-3 gap-y-0.5 text-sm">
              <dt className="text-fg-muted">Management:</dt>
              <dd className="font-mono text-xs leading-5">{n.management || "None"}</dd>
              <dt className="text-fg-muted">Transit:</dt>
              <dd className="font-mono text-xs leading-5">{n.transit || "None"}</dd>
              <dt className="text-fg-muted">Name Server:</dt>
              <dd className="font-mono text-xs leading-5">
                {n.ns_name ? `${n.ns_name} ` : ""}
                {n.loopback || "None"}
              </dd>
              {v.pair && (
                <>
                  <dt className="text-fg-muted">Pair Link:</dt>
                  <dd className="font-mono text-xs leading-5">{n.link || "None"}</dd>
                </>
              )}
            </dl>
          </div>
        ))}
      </div>
    </Card>
  );
}

function LastChange({ v }: { v: NetworkView }) {
  const last = v.last;
  const job = useJob(last?.outcome === "running" ? last.job_id : undefined);
  if (!last?.outcome) return null;
  const o = netOutcome(last.outcome);
  return (
    <Callout tone={o.tone === "neutral" ? "info" : o.tone} title={`Last Change: ${o.title}`}>
      {o.explain}
      <span className="mt-1 flex flex-wrap gap-x-4 text-xs text-fg-muted">
        {last.by && <span>By: {last.by}</span>}
        {last.at && <span>At: {fmtTime(last.at)}</span>}
        {last.tx_id && <span>Transaction: {last.tx_id}</span>}
        {last.standby && <span>Standby: {last.standby}</span>}
        {last.job_id ? (
          <span>
            Job:{" "}
            <Link to="/jobs/$id" params={{ id: String(last.job_id) }} className="text-accent hover:underline">
              {last.job_id}
            </Link>
            {job.data?.status ? ` (${job.data.status})` : ""}
          </span>
        ) : null}
      </span>
      {last.error && <span className="mt-1 block text-err">{last.error}</span>}
    </Callout>
  );
}

function SummaryTables({ v, model, onModel, editable }: { v: NetworkView; model?: Record<string, unknown>; onModel: (m: Record<string, unknown>) => void; editable: boolean }) {
  const s = v.summary;
  const transits = modelTransits(model);
  return (
    <>
      <Card>
        <CardHeader
          title="Interfaces"
          description="The links of the model: static addresses or DHCP. The live column is what the active node runs now."
          actions={
            <span className="text-xs text-fg-muted">
              {netFields.router_id.title}: <span className="font-mono">{s.router_id || "None"}</span>
            </span>
          }
        />
        <Table>
          <thead>
            <tr>
              <H k="interface" />
              <H k="kind" />
              <H k="addresses" />
              <Th>Live</Th>
              <Th>MTU</Th>
            </tr>
          </thead>
          <tbody>
            {(s.interfaces ?? []).map((i) => {
              const live = (v.live ?? []).find((l) => l.name === i.name);
              return (
                <tr key={i.name}>
                  <Td className="font-mono text-xs">
                    {i.name}
                    {!i.enabled && (
                      <Badge tone="warn" className="ml-2">
                        Disabled
                      </Badge>
                    )}
                    {i.description && <span className="block font-sans text-fg-muted">{i.description}</span>}
                  </Td>
                  <Td>{i.kind}</Td>
                  <Td className="font-mono text-xs">
                    {i.dhcp4 ? "DHCP" : (i.addresses ?? []).join(", ") || "None"}
                    {i.gateway4 && <span className="block text-fg-muted">Gateway: {i.gateway4}</span>}
                  </Td>
                  <Td className="font-mono text-xs">
                    {live ? (live.addresses ?? []).filter((a) => a.scope !== "link").map((a) => a.cidr).join(", ") || "Up" : <span className="text-fg-subtle">Not Present</span>}
                  </Td>
                  <Td className="tabular-nums">{i.mtu || "Default"}</Td>
                </tr>
              );
            })}
          </tbody>
        </Table>
      </Card>
      <Card>
        <CardHeader
          title="OSPF Transits"
          description="OSPF on each transit link. Cost, priority, timers and BFD are edited here; the area, network type and authentication in the Advanced model."
        />
        {transits.length === 0 ? (
          <Empty title="No Transits">The model has no routing transits: EasyDNS announces nothing into OSPF.</Empty>
        ) : (
          <Table>
            <thead>
              <tr>
                <H k="interface" />
                <H k="area" />
                <H k="network" />
                {ospfEditFields.map((f) => (
                  <H key={f} k={f} />
                ))}
                <H k="auth" />
                <H k="bfd" />
              </tr>
            </thead>
            <tbody>
              {transits.map((t, idx) => {
                const sum = (s.transits ?? [])[idx];
                return (
                  <tr key={`${t.interface}-${idx}`}>
                    <Td className="font-mono text-xs">{t.interface}</Td>
                    <Td>{t.ospf ? sum?.area || "0.0.0.0" : "No OSPF"}</Td>
                    <Td>{t.ospf ? sum?.network || "broadcast" : ""}</Td>
                    {ospfEditFields.map((f) => (
                      <Td key={f}>
                        {t.ospf && (
                          <Input
                            type="number"
                            min={0}
                            className="h-7 w-20 text-xs tabular-nums"
                            value={t.ospf[f]}
                            disabled={!editable}
                            aria-label={`${netFields[f].title} on ${t.interface}`}
                            onChange={(e) => model && onModel(setTransitOSPF(model, idx, f, Math.max(0, Number(e.target.value) || 0)))}
                          />
                        )}
                      </Td>
                    ))}
                    <Td>{t.ospf ? sum?.auth || "none" : ""}</Td>
                    <Td>
                      {t.ospf && (
                        <Switch
                          checked={t.ospf.bfd}
                          disabled={!editable}
                          label={`BFD on ${t.interface}`}
                          onCheckedChange={(b) => model && onModel(setTransitOSPF(model, idx, "bfd", b))}
                        />
                      )}
                    </Td>
                  </tr>
                );
              })}
            </tbody>
          </Table>
        )}
      </Card>
      <Card>
        <CardHeader
          title="Announced Prefixes"
          description="The name server loopbacks and floating /32s EasyDNS announces. On a pair the floating /32s are announced only by the active node."
          actions={
            <span className="flex gap-x-4 text-xs text-fg-muted">
              <span>
                {netFields.import.title}: {s.import || "all"}
              </span>
              <span>
                {netFields.asn.title}: {s.asn || "None"}
              </span>
            </span>
          }
        />
        <Table>
          <thead>
            <tr>
              <H k="prefix" />
              <H k="kind" />
              <H k="interface" />
              <H k="via" />
            </tr>
          </thead>
          <tbody>
            {(s.advertise ?? []).map((a) => (
              <tr key={a.prefix}>
                <Td className="font-mono text-xs">
                  {a.prefix}
                  {a.description && <span className="block font-sans text-fg-muted">{a.description}</span>}
                </Td>
                <Td>{a.kind || "static"}</Td>
                <Td className="font-mono text-xs">{a.interface || "None"}</Td>
                <Td>{(a.via ?? []).map((x) => x.toUpperCase()).join(", ") || "None"}</Td>
              </tr>
            ))}
          </tbody>
        </Table>
      </Card>
      {((s.neighbors ?? []).length > 0 || (s.routes ?? []).length > 0) && (
        <Card>
          <CardHeader title="BGP and Static Routes" description={`${netFields.neighbors.explain} ${netFields.routes.explain}`} />
          <Table>
            <thead>
              <tr>
                <Th>Kind</Th>
                <Th>Address or Destination</Th>
                <Th>AS or Gateway</Th>
                <Th>Detail</Th>
              </tr>
            </thead>
            <tbody>
              {(s.neighbors ?? []).map((n) => (
                <tr key={`n-${n.address}`}>
                  <Td>BGP Neighbor</Td>
                  <Td className="font-mono text-xs">{n.address}</Td>
                  <Td className="tabular-nums">AS {n.remote_asn}</Td>
                  <Td className="text-xs">
                    {n.update_source && <>Update Source: {n.update_source} </>}
                    {n.bfd && "BFD "}
                    {n.shutdown && <span className="text-warn">Shut Down</span>}
                  </Td>
                </tr>
              ))}
              {(s.routes ?? []).map((r) => (
                <tr key={`r-${r.destination}-${r.gateway}`}>
                  <Td>Static Route</Td>
                  <Td className="font-mono text-xs">{r.destination}</Td>
                  <Td className="font-mono text-xs">{r.gateway || "None"}</Td>
                  <Td className="text-xs">
                    {r.interface && <>Interface: {r.interface} </>}
                    {r.metric ? <>Metric: {r.metric}</> : null}
                  </Td>
                </tr>
              ))}
            </tbody>
          </Table>
        </Card>
      )}
    </>
  );
}

function ReviewDialog({
  open,
  onOpenChange,
  preview,
  error,
  applying,
  onApply,
  pair,
}: {
  open: boolean;
  onOpenChange: (o: boolean) => void;
  preview?: NetPreview;
  error: unknown;
  applying: boolean;
  onApply: () => void;
  pair: boolean;
}) {
  const [file, setFile] = useState(0);
  const files = (preview?.files ?? []).filter((f) => f.status !== "unchanged").map((f) => ({ ...f, name: f.path.split("/").pop() ?? f.path }));
  const f = files[Math.min(file, Math.max(files.length - 1, 0))];
  const blocked = !preview || (preview.problems ?? []).length > 0 || !preview.changed;
  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      wide
      title="Review the EasyDNS Network Change"
      description={
        pair
          ? "EasyDNS's own preview on the active node. Apply: the active node applies it, the core confirms it before EasyDNS's deadline (or EasyDNS reverts it), then the standby is brought up to date."
          : "EasyDNS's own preview. Apply: the node applies it and the core confirms it before EasyDNS's deadline (or EasyDNS reverts it)."
      }
      footer={
        <>
          <Button variant="ghost" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button onClick={onApply} loading={applying} disabled={blocked}>
            Apply
          </Button>
        </>
      }
    >
      <div className="space-y-3">
        <ErrorBox error={error} />
        {!preview && !error && <Spinner />}
        {preview && !preview.changed && <Callout tone="info">Nothing changes: the node already runs this model.</Callout>}
        {(preview?.problems ?? []).map((p) => (
          <Callout key={p} tone="err" title="Problem">
            {p}
          </Callout>
        ))}
        {(preview?.warnings ?? []).map((w) => (
          <Callout key={w} tone="warn" title="Warning">
            {w}
          </Callout>
        ))}
        {preview?.takeover && (
          <Callout tone="warn" title="Takeover">
            The change takes over an interface EasyDNS did not manage before.
          </Callout>
        )}
        {files.length > 0 && (
          <div>
            <div className="mb-2 flex flex-wrap gap-1.5">
              {files.map((x, i) => (
                <Button key={x.path} size="sm" variant={x === f ? "secondary" : "ghost"} onClick={() => setFile(i)}>
                  {x.name} <Badge tone={x.status === "new" ? "ok" : x.status === "deleted" ? "err" : "info"}>{x.status}</Badge>
                </Button>
              ))}
            </div>
            {f && (
              <div className="h-80 overflow-hidden rounded-md border border-line">
                <Suspense fallback={<Spinner />}>
                  <DiffViewer original={f.before ?? ""} modified={f.after ?? ""} language={f.name.endsWith(".conf") ? "frr" : "ini"} path={`easydns-${f.name}`} />
                </Suspense>
              </div>
            )}
          </div>
        )}
      </div>
    </Dialog>
  );
}

export function NetworkTab() {
  const can = useCan();
  // EasyManager owns the servers' network: read-only here.
  const delegate = useDelegate().delegate;
  const manage = can("easydns.manage") && !delegate;
  const qc = useQueryClient();
  const q = useQuery({
    queryKey: ["easydns-network"],
    queryFn: () => unwrap(api.GET("/easydns/network")),
    refetchInterval: (s) => (s.state.data?.last?.outcome === "running" ? 2_000 : 30_000),
    retry: false,
  });
  const v = q.data;
  const [text, setText] = useState<string | null>(null);
  const [advanced, setAdvanced] = useState(false);
  const [reviewing, setReviewing] = useState(false);
  const read = v?.model;
  const current = text ?? modelText(read);
  const parsed = parseModel(current);
  const dirty = text !== null && modelChanged(read, current);

  const running = v?.last?.outcome === "running";

  const preview = useMutation({
    mutationFn: () => unwrap(api.POST("/easydns/network/preview", { body: { model: parsed.model ?? {} } })),
  });
  const apply = useMutation({
    mutationFn: () => unwrap(api.POST("/easydns/network/apply", { body: { model: parsed.model ?? {} } })),
    onSuccess: (r) => {
      toast.success(`Applying on EasyDNS (job ${r.job_id})`);
      setReviewing(false);
      setText(null);
      void qc.invalidateQueries({ queryKey: ["easydns-network"] });
    },
  });

  if (q.isLoading) return <Spinner />;
  if (q.error) return <ErrorBox error={q.error} />;
  if (!v) return null;
  const editable = manage && !running && !v.pending;

  return (
    <div className="space-y-4">
      <NodesCard v={v} />
      <BGPCard />
      {v.error && <ErrorBox error={v.error} />}
      <LastChange v={v} />
      {v.pending && (
        <Callout tone="warn" title="A Change Waits for Confirmation">
          Transaction {v.pending.id} on EasyDNS{v.pending.deadline ? `, reverted at ${fmtTime(v.pending.deadline)} unless confirmed` : ""}. A change
          the core started is confirmed by the core; one made on EasyDNS's console is confirmed there.
        </Callout>
      )}
      {(v.warnings ?? []).map((w) => (
        <Callout key={w} tone="warn">
          {w}
        </Callout>
      ))}
      {v.pair && (
        <Callout tone="info">
          Each node's own transit address, router ID and loopback come from its node identity: EasyDNS does not take them in the shared model.
        </Callout>
      )}
      {v.summary && <SummaryTables v={v} model={parsed.model} onModel={(m) => setText(modelText(m))} editable={editable} />}
      <Card>
        <CardHeader
          title={
            <span className="flex items-center gap-2">
              <Braces className="size-4" /> Advanced: Whole Model
            </span>
          }
          description="The whole network model as EasyDNS keeps it. Every field is sent back: what is removed here is removed on EasyDNS."
          actions={
            <Button size="sm" variant="outline" onClick={() => setAdvanced(!advanced)}>
              {advanced ? "Hide" : "Show"}
            </Button>
          }
        />
        {advanced && (
          <div className="h-96">
            <Suspense fallback={<Spinner />}>
              <CodeEditor value={current} language="json" path="easydns-network.json" readOnly={!editable} onChange={(t) => setText(t)} />
            </Suspense>
          </div>
        )}
        {parsed.error && <p className="px-4 py-2 text-sm text-err">{parsed.error}</p>}
      </Card>
      <PageActionBar>
        {dirty ? <Badge tone="warn">Unsaved Changes</Badge> : <Badge>No Changes</Badge>}
        {!manage && <Badge>{delegate ? "Read Only: Managed By EasyManager" : "Read Only: Needs easydns.manage"}</Badge>}
        <Button variant="ghost" disabled={!dirty} onClick={() => setText(null)}>
          Discard
        </Button>
        <Button
          disabled={!dirty || !editable || !!parsed.error}
          onClick={() => {
            setReviewing(true);
            preview.mutate();
          }}
        >
          <Network className="size-4" /> Review & Apply
        </Button>
      </PageActionBar>
      <ReviewDialog
        open={reviewing}
        onOpenChange={(o) => {
          setReviewing(o);
          if (!o) {
            preview.reset();
            apply.reset();
          }
        }}
        preview={preview.data}
        error={preview.error ?? apply.error}
        applying={apply.isPending}
        onApply={() => apply.mutate()}
        pair={!!v.pair}
      />
    </div>
  );
}
