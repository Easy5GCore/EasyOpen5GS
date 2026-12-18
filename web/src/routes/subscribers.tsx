// The subscribers list: search and filters (data network, slice, status),
// a summary of the whole set, bulk select to export or delete, per-row
// copy-profile, new from a template, CSV import and the SIM generator.
import { useMemo, useState } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import {
  ChevronDown,
  ChevronLeft,
  ChevronRight,
  Copy,
  Dices,
  Download,
  FileUp,
  KeyRound,
  MoreHorizontal,
  Plus,
  Search,
  Trash2,
  Upload,
  Users,
  X,
} from "lucide-react";
import { useCan } from "@/lib/auth";
import { api, unwrap, type SubscriberImportResult as ImportResult } from "@/lib/api";
import { cn } from "@/lib/utils";
import { TEMPLATES, CSV_HEADER, ambrOf, csvRows, download, fmtRate, type SubscriberSummary } from "@/lib/subscribers";
import { Page } from "@/components/layout/AppShell";
import {
  Badge,
  Button,
  Callout,
  Card,
  Confirm,
  Dialog,
  Empty,
  ErrorBox,
  Input,
  Menu,
  MenuItem,
  MenuSeparator,
  PageHeader,
  Select,
  Spinner,
  Table,
  Td,
  Textarea,
  Th,
  Tip,
} from "@/components/ui";
import { SimGenerator } from "@/components/subscribers/SimGenerator";
import { deviceOf, type DeviceNames } from "@/lib/device";
import { useDeviceNames } from "@/components/subscribers/useDeviceNames";
import { RatBadge, useRAN } from "@/components/ran/parts";
import { RAT, liveSessions, liveStatus, ratOf, sinceTip, ueState, uesByIMSI, wifiSourceTip, type RANUE } from "@/lib/ran";

const pageSize = 50;
type Status = "" | "granted" | "barred";

export function SubscribersPage() {
  const can = useCan();
  const navigate = useNavigate();
  const qc = useQueryClient();
  const writable = can("subscribers.write");
  const [q, setQ] = useState("");
  const [dnn, setDnn] = useState("");
  const [slice, setSlice] = useState("");
  const [status, setStatus] = useState<Status>("");
  const [offset, setOffset] = useState(0);
  const [sel, setSel] = useState<Set<string>>(new Set());
  const [importing, setImporting] = useState(false);
  const [generating, setGenerating] = useState(false);
  const [deleting, setDeleting] = useState<string[]>();
  const [exportKeys, setExportKeys] = useState<string[]>();

  const open = (imsi: string) => navigate({ to: "/subscribers/$imsi", params: { imsi } });
  // Live state from the MME/AMF/SMF info API, joined by IMSI.
  const ran = useRAN();
  const deviceNames = useDeviceNames();
  const live = useMemo(() => uesByIMSI(ran.data?.ues), [ran.data]);
  const liveKnown = !!ran.data && !ran.data.ues_hidden;
  const attached = new Set((ran.data?.ues ?? []).map((u) => u.imsi)).size;
  const attached4 = (ran.data?.ues ?? []).filter((u) => u.rat === "4g").length;
  const attached5 = (ran.data?.ues ?? []).filter((u) => u.rat === "5g").length;
  const go = (href: string) => navigate({ href });
  const filtered = !!(q || dnn || slice || status);
  const { data, error, isLoading, isFetching } = useQuery({
    queryKey: ["subscribers", q, dnn, slice, status, offset],
    queryFn: () => unwrap(api.GET("/subscribers", { params: { query: { q, dnn, slice, status, offset, limit: pageSize } } })),
    placeholderData: keepPreviousData,
    refetchInterval: 15_000,
  });
  const facets = useQuery({
    queryKey: ["subscriber-facets"],
    queryFn: () => unwrap(api.GET("/subscribers/facets")),
    retry: false,
    refetchInterval: 30_000,
  });
  const total = data?.total ?? 0;
  const items = data?.items ?? [];
  const f = facets.data;
  const reset = (fn: () => void) => {
    fn();
    setOffset(0);
  };

  const exportCsv = useMutation({
    mutationFn: (x: { imsis: string[]; keys: boolean }) => unwrap(api.POST("/subscribers/export", { body: { imsis: x.imsis, keys: x.keys } })),
    onSuccess: (r, x) => {
      download(`subscribers-${x.imsis.length}${x.keys ? "-with-keys" : ""}.csv`, r.csv);
      setExportKeys(undefined);
      toast.success(`Exported ${x.imsis.length - (r.missing ?? []).length} subscriber${x.imsis.length === 1 ? "" : "s"}`);
    },
    onError: (e) => toast.error((e as Error).message),
  });
  const removeMany = useMutation({
    mutationFn: (imsis: string[]) => unwrap(api.POST("/subscribers/delete", { body: { imsis } })),
    onSuccess: (r) => {
      setDeleting(undefined);
      setSel(new Set());
      void qc.invalidateQueries({ queryKey: ["subscribers"] });
      void qc.invalidateQueries({ queryKey: ["subscriber-facets"] });
      const n = (r.deleted ?? []).length;
      toast.success(`${n} subscriber${n === 1 ? "" : "s"} deleted`);
    },
  });

  const pageAll = items.length > 0 && items.every((s) => sel.has(s.imsi));
  const toggle = (imsi: string, on: boolean) =>
    setSel((cur) => {
      const n = new Set(cur);
      if (on) n.add(imsi);
      else n.delete(imsi);
      return n;
    });
  const selected = [...sel];

  // Filter choices: the facets over all subscribers, else (an older API)
  // what this page shows.
  const dnnChoices = useMemo(
    () => f?.dnns ?? [...new Set(items.flatMap((s) => s.dnns ?? []))].sort().map((value) => ({ value, count: 0 })),
    [f, items],
  );
  const sliceChoices = useMemo(
    () => f?.slices ?? [...new Set(items.flatMap((s) => s.slices ?? []))].sort().map((value) => ({ value, count: 0 })),
    [f, items],
  );

  return (
    <Page wide>
      <PageHeader
        icon={<Users className="size-4.5" />}
        title="Subscribers"
        description="The SIM cards this core accepts, stored in Open5GS's MongoDB: their keys, status, rates, slices and data networks."
        actions={
          writable && (
            <>
              <Button variant="outline" size="sm" onClick={() => setImporting(true)}>
                <FileUp className="size-3.5" /> Import CSV
              </Button>
              <Button variant="outline" size="sm" onClick={() => setGenerating(true)}>
                <Dices className="size-3.5" /> Generate SIMs
              </Button>
              <Menu
                trigger={
                  <Button variant="primary" size="sm">
                    <Plus className="size-3.5" /> Add subscriber <ChevronDown className="size-3.5 opacity-70" />
                  </Button>
                }
              >
                <div className="px-2.5 pt-1 pb-1.5 text-[11px] font-semibold tracking-wide text-fg-subtle uppercase">Start from a template</div>
                {TEMPLATES.map((t) => (
                  <MenuItem key={t.id} onSelect={() => void go(`/subscribers/new?template=${t.id}`)}>
                    <div className="flex max-w-72 flex-col whitespace-normal">
                      <span>{t.title}</span>
                      <span className="text-xs text-fg-muted">{t.description}</span>
                    </div>
                  </MenuItem>
                ))}
              </Menu>
            </>
          )
        }
      />

      {f && (
        <div className="mb-4 grid grid-cols-2 gap-3 md:grid-cols-3 xl:grid-cols-5">
          <Stat label="Subscribers" value={f.total} />
          {liveKnown && (
            <Stat
              label="Attached now"
              value={attached}
              hint={`4G ${attached4} · 5G ${attached5} (MME and AMF)`}
            />
          )}
          <Stat
            label="Barred"
            value={f.barred}
            tone={f.barred ? "warn" : undefined}
            hint="Operator determined barring"
            onClick={f.barred ? () => reset(() => setStatus(status === "barred" ? "" : "barred")) : undefined}
            active={status === "barred"}
          />
          <Stat
            label="With IMS voice"
            value={f.with_ims}
            hint="Subscribed to the ims data network"
            onClick={dnnChoices.some((d) => d.value === "ims") ? () => reset(() => setDnn(dnn === "ims" ? "" : "ims")) : undefined}
            active={dnn === "ims"}
          />
          <Stat label="Fixed addresses" value={f.static} hint="A static IP on a data network" />
        </div>
      )}

      <div className="mb-3 flex flex-wrap items-center gap-2">
        <div className="relative w-72 max-w-full">
          <Search className="pointer-events-none absolute top-1/2 left-2.5 size-4 -translate-y-1/2 text-fg-subtle" />
          <Input className="pl-8" placeholder="Search IMSI or MSISDN" aria-label="Search" value={q} onChange={(e) => reset(() => setQ(e.target.value))} />
        </div>
        <Select aria-label="Data network" className="w-44" value={dnn} onChange={(e) => reset(() => setDnn(e.target.value))}>
          <option value="">All data networks</option>
          {dnnChoices.map((d) => (
            <option key={d.value} value={d.value}>
              {d.value}
              {d.count ? ` (${d.count})` : ""}
            </option>
          ))}
        </Select>
        <Select aria-label="Slice" className="w-36" value={slice} onChange={(e) => reset(() => setSlice(e.target.value))}>
          <option value="">All slices</option>
          {sliceChoices.map((d) => (
            <option key={d.value} value={d.value}>
              {d.value}
              {d.count ? ` (${d.count})` : ""}
            </option>
          ))}
        </Select>
        <Select aria-label="Status" className="w-36" value={status} onChange={(e) => reset(() => setStatus(e.target.value as Status))}>
          <option value="">Any status</option>
          <option value="granted">Service granted</option>
          <option value="barred">Barred</option>
        </Select>
        {filtered && (
          <Button size="sm" variant="ghost" onClick={() => reset(() => (setQ(""), setDnn(""), setSlice(""), setStatus("")))}>
            <X className="size-3.5" /> Clear
          </Button>
        )}
        {isFetching && <Spinner />}
        <span className="ml-auto text-[12.5px] text-fg-muted">
          {total} subscriber{total === 1 ? "" : "s"}
          {filtered && f ? ` of ${f.total}` : ""}
        </span>
      </div>
      <ErrorBox error={error} className="mb-3" />

      {isLoading ? (
        <Spinner />
      ) : !items.length ? (
        <Card>
          <Empty icon={<Users className="size-5" />} title={filtered ? "No subscriber matches" : "No subscribers yet"}>
            {!filtered && writable && "Add SIMs one by one from a template, generate a batch of new ones, or import them from a CSV file."}
          </Empty>
        </Card>
      ) : (
        <Card className="overflow-hidden">
          {sel.size > 0 && (
            <div className="flex flex-wrap items-center gap-2 border-b border-line bg-accent-soft/40 px-3 py-2 text-[13px]">
              <span className="font-medium">{sel.size} selected</span>
              <Button size="sm" variant="ghost" onClick={() => setSel(new Set())}>
                Clear
              </Button>
              <div className="ml-auto flex flex-wrap items-center gap-2">
                <Button size="sm" variant="outline" loading={exportCsv.isPending} onClick={() => exportCsv.mutate({ imsis: selected, keys: false })}>
                  <Download className="size-3.5" /> Export CSV
                </Button>
                {can("subscribers.keys") && (
                  <Button size="sm" variant="outline" onClick={() => setExportKeys(selected)}>
                    <KeyRound className="size-3.5" /> Export with keys
                  </Button>
                )}
                {writable && (
                  <Button size="sm" variant="outline" onClick={() => setDeleting(selected)}>
                    <Trash2 className="size-3.5 text-err" /> Delete
                  </Button>
                )}
              </div>
            </div>
          )}
          <Table>
            <thead>
              <tr>
                <Th className="w-9 pr-0">
                  <input
                    type="checkbox"
                    aria-label="Select this page"
                    className="size-3.5 accent-[var(--accent)]"
                    checked={pageAll}
                    onChange={(e) => {
                      const on = e.target.checked;
                      setSel((cur) => {
                        const n = new Set(cur);
                        for (const s of items) {
                          if (on) n.add(s.imsi);
                          else n.delete(s.imsi);
                        }
                        return n;
                      });
                    }}
                  />
                </Th>
                <Th>IMSI</Th>
                <Th>MSISDN</Th>
                <Th title="The phone behind the SIM: its name from EasyIMS (the SIP User-Agent of its registration), else its TAC (the model code in the IMEISV) from the MME/AMF now or the last attach">Device</Th>
                <Th title="Whether the SIM may use the network (granted, or barred by the operator)">Access</Th>
                {liveKnown && (
                  <>
                    <Th title="Live, from the MME (4G) and AMF (5G): attached, registered, idle or detached now">Status</Th>
                    <Th title="The data network (APN) of each live session">APN</Th>
                    <Th title="The address the SMF gave the phone for each live session">UE IP</Th>
                  </>
                )}
                <Th>Data networks</Th>
                <Th className="hidden lg:table-cell">Slices</Th>
                <Th className="hidden text-right md:table-cell">UE-AMBR ↑ / ↓</Th>
                <Th className="w-10" />
              </tr>
            </thead>
            <tbody>
              {items.map((s) => (
                <Row
                  key={s.imsi}
                  s={s}
                  checked={sel.has(s.imsi)}
                  onCheck={(v) => toggle(s.imsi, v)}
                  onOpen={() => void open(s.imsi)}
                  writable={writable}
                  live={liveKnown ? (live.get(s.imsi) ?? []) : undefined}
                  deviceNames={deviceNames}
                  onCopy={() => void go(`/subscribers/new?from=${encodeURIComponent(s.imsi)}`)}
                  onExport={() => exportCsv.mutate({ imsis: [s.imsi], keys: false })}
                  onDelete={() => setDeleting([s.imsi])}
                />
              ))}
            </tbody>
          </Table>
          {total > pageSize && (
            <div className="flex items-center justify-end gap-2 border-t border-line px-3 py-2 text-[12.5px] text-fg-muted">
              {offset + 1}–{Math.min(offset + pageSize, total)} of {total}
              <Button size="icon" variant="ghost" aria-label="Previous page" disabled={offset === 0} onClick={() => setOffset(Math.max(0, offset - pageSize))}>
                <ChevronLeft className="size-4" />
              </Button>
              <Button size="icon" variant="ghost" aria-label="Next page" disabled={offset + pageSize >= total} onClick={() => setOffset(offset + pageSize)}>
                <ChevronRight className="size-4" />
              </Button>
            </div>
          )}
        </Card>
      )}

      {importing && <ImportCsv onClose={() => setImporting(false)} />}
      {generating && <SimGenerator writable={writable} onClose={() => setGenerating(false)} />}
      <Confirm
        open={!!deleting}
        onOpenChange={(v) => !v && setDeleting(undefined)}
        title={deleting?.length === 1 ? `Delete subscriber ${deleting[0]}?` : `Delete ${deleting?.length ?? 0} subscribers?`}
        confirmLabel="Delete"
        danger
        loading={removeMany.isPending}
        onConfirm={() => deleting && removeMany.mutate(deleting)}
      >
        <p>
          These SIMs can no longer attach. Phones attached now keep working until they detach. The keys are gone for good: export them first if you may need
          the SIMs again.
        </p>
        {deleting && deleting.length > 1 && (
          <p className="mono mt-2 max-h-24 overflow-auto text-xs break-all text-fg-muted">
            {deleting.slice(0, 40).join(", ")}
            {deleting.length > 40 ? ` … and ${deleting.length - 40} more` : ""}
          </p>
        )}
        <ErrorBox error={removeMany.error} className="mt-3" />
      </Confirm>
      <Confirm
        open={!!exportKeys}
        onOpenChange={(v) => !v && setExportKeys(undefined)}
        title={`Export ${exportKeys?.length ?? 0} subscriber${exportKeys?.length === 1 ? "" : "s"} with keys?`}
        confirmLabel="Export with keys"
        loading={exportCsv.isPending}
        onConfirm={() => exportKeys && exportCsv.mutate({ imsis: exportKeys, keys: true })}
      >
        The file holds each SIM's K and OPc: anyone with it can clone the SIMs. The export is recorded in the audit log. Keep the file somewhere safe and
        delete it when done.
      </Confirm>
    </Page>
  );
}

function Stat({
  label,
  value,
  hint,
  tone,
  onClick,
  active,
}: {
  label: string;
  value: number;
  hint?: string;
  tone?: "warn";
  onClick?: () => void;
  active?: boolean;
}) {
  const body = (
    <>
      <div className="label-caps">{label}</div>
      <div className={cn("mt-1 text-xl font-semibold tabular-nums", tone === "warn" && value > 0 && "text-warn")}>{value.toLocaleString()}</div>
      {hint && <div className="mt-0.5 text-xs leading-snug text-fg-subtle">{hint}</div>}
    </>
  );
  const cls = cn("panel min-w-0 px-4 py-3 text-left", active && "border-accent ring-1 ring-accent/40");
  return onClick ? (
    <button type="button" className={cn(cls, "cursor-pointer hover:bg-surface-2")} onClick={onClick} aria-pressed={active}>
      {body}
    </button>
  ) : (
    <div className={cls}>{body}</div>
  );
}

/** LiveStatus is the Status pill of a SIM's live contexts, one line each:
 * the state (Attached / Registered / Idle / Wi-Fi), a small RAT pill, and the
 * detail (since when, the Wi-Fi source) in the tooltip. */
function LiveStatus({ ues }: { ues: RANUE[] }) {
  if (ues.length === 0) {
    return (
      <div className="flex h-5 items-center">
        <Tip content="Neither the MME nor the AMF holds a context for this IMSI now: the phone is off, out of coverage, or detached.">
          <Badge className="cursor-default">Detached</Badge>
        </Tip>
      </div>
    );
  }
  return (
    <div className="flex flex-col items-start gap-1">
      {ues.map((u) => {
        const st = liveStatus(u);
        const core = RAT[ratOf(u.rat)].core;
        return (
          <span key={u.rat} className="flex h-5 items-center gap-1.5">
            <Tip
              content={
                <span>
                  {ueState(u).tip}
                  {u.rat === "wifi" ? ` ${wifiSourceTip(u.wifi_source)}` : ""}
                  {u.since ? ` Since ${new Date(u.since).toLocaleString()}: ${sinceTip(u.since_source, "ue", core)}` : ""}
                </span>
              }
            >
              <Badge tone={st.tone} className="cursor-default">
                {st.label}
              </Badge>
            </Tip>
            {u.rat !== "wifi" && <RatBadge rat={u.rat} epdg={u.epdg} />}
          </span>
        );
      })}
    </div>
  );
}

/** SessionLines is the APN or UE IP column: one quiet mono line per session,
 * kept in step so the APN and its address sit on the same row. */
function SessionLines({ ues, col }: { ues: RANUE[]; col: "apn" | "ip" }) {
  const rows = liveSessions(ues);
  if (rows.length === 0) return <div className="flex h-5 items-center text-fg-subtle">—</div>;
  return (
    <div className="flex flex-col gap-1">
      {rows.map((x) => (
        <div key={`${x.dnn.toLowerCase()}|${x.ipv4}|${x.ipv6}`} className="mono flex h-5 items-center text-[12.5px]">
          {col === "apn" ? (
            <span className="text-fg-muted">{x.dnn}</span>
          ) : (
            <span className="text-accent" title={x.ipv6 ? `IPv6 ${x.ipv6}` : undefined}>
              {x.ipv4 || x.ipv6 || "—"}
              {x.ipv4 && x.ipv6 && <span className="ml-1 text-fg-subtle">+v6</span>}
            </span>
          )}
        </div>
      ))}
    </div>
  );
}

function Row({
  s,
  checked,
  onCheck,
  onOpen,
  writable,
  live,
  deviceNames,
  onCopy,
  onExport,
  onDelete,
}: {
  s: SubscriberSummary;
  checked: boolean;
  onCheck: (v: boolean) => void;
  onOpen: () => void;
  writable: boolean;
  /** The live contexts (undefined: live state not available). */
  live?: RANUE[];
  /** What EasyIMS reported (undefined: not loaded). */
  deviceNames?: DeviceNames;
  onCopy: () => void;
  onExport: () => void;
  onDelete: () => void;
}) {
  const a = ambrOf(s);
  const barred = s.subscriber_status === 1;
  const msisdn = s.msisdn ?? [];
  const device = deviceOf(s.imeisv, live?.find((u) => u.pei)?.pei, deviceNames, s.imsi);
  return (
    <tr className={cn("cursor-pointer hover:bg-surface-2", checked && "bg-accent-soft/30")} onClick={onOpen}>
      <Td className="pr-0" onClick={(e) => e.stopPropagation()}>
        <input type="checkbox" aria-label={`Select ${s.imsi}`} className="size-3.5 accent-[var(--accent)]" checked={checked} onChange={(e) => onCheck(e.target.checked)} />
      </Td>
      <Td className="mono whitespace-nowrap">
        <Link to="/subscribers/$imsi" params={{ imsi: s.imsi }} className="hover:text-accent" onClick={(e) => e.stopPropagation()}>
          {s.imsi}
        </Link>
      </Td>
      <Td className="mono max-w-40 truncate" title={msisdn.join(", ")}>
        {msisdn[0] ?? <span className="text-fg-subtle">—</span>}
        {msisdn.length > 1 && <span className="ml-1.5 text-fg-subtle">+{msisdn.length - 1}</span>}
      </Td>
      <Td className="whitespace-nowrap">
        {device ? (
          <span
            className={cn("cursor-default text-[12px]", device.named ? "text-fg" : "mono text-fg-muted", device.stale && "italic text-fg-muted")}
            title={device.tip}
          >
            {device.label}
          </span>
        ) : (
          <span className="text-fg-subtle">—</span>
        )}
      </Td>
      <Td className="whitespace-nowrap">
        <div className="flex flex-wrap items-center gap-1">
          {barred ? (
            <Badge tone="warn" title={`Operator determined barring, bits ${s.operator_determined_barring ?? 0}`}>
              barred
            </Badge>
          ) : (
            <Badge tone="ok">granted</Badge>
          )}
          {s.network_access_mode === 2 && <Badge title="Network access mode: only packet (no CS fallback / SMS over SGs)">data only</Badge>}
        </div>
      </Td>
      {live && (
        <>
          <Td className="whitespace-nowrap">
            <LiveStatus ues={live} />
          </Td>
          <Td className="whitespace-nowrap">
            <SessionLines ues={live} col="apn" />
          </Td>
          <Td className="whitespace-nowrap">
            <SessionLines ues={live} col="ip" />
          </Td>
        </>
      )}
      <Td>
        <div className="flex max-w-72 flex-wrap items-center gap-1">
          {(s.dnns ?? []).map((d) => (
            <Badge key={d} tone={d.toLowerCase() === "ims" ? "info" : "neutral"} className="max-w-40 truncate">
              {d}
            </Badge>
          ))}
          {(s.static_ips ?? []).length > 0 && (
            <Badge tone="accent" title={`Fixed: ${(s.static_ips ?? []).join(", ")}`}>
              static IP
            </Badge>
          )}
        </div>
      </Td>
      <Td className="mono hidden max-w-40 truncate text-[12.5px] text-fg-muted lg:table-cell" title={(s.slices ?? []).join(", ")}>
        {(s.slices ?? []).join(", ") || "—"}
      </Td>
      <Td className="mono hidden text-right text-[12.5px] whitespace-nowrap text-fg-muted md:table-cell">
        {fmtRate(a.uplink)} / {fmtRate(a.downlink)}
      </Td>
      <Td className="pl-0 text-right" onClick={(e) => e.stopPropagation()}>
        <Menu
          trigger={
            <Button size="icon" variant="ghost" aria-label={`Actions for ${s.imsi}`}>
              <MoreHorizontal className="size-4" />
            </Button>
          }
        >
          <MenuItem onSelect={onOpen}>Open</MenuItem>
          {writable && (
            <MenuItem onSelect={onCopy}>
              <Copy className="size-3.5 text-fg-subtle" /> Copy profile to a new SIM
            </MenuItem>
          )}
          <MenuItem onSelect={onExport}>
            <Download className="size-3.5 text-fg-subtle" /> Export CSV
          </MenuItem>
          {writable && (
            <>
              <MenuSeparator />
              <MenuItem danger onSelect={onDelete}>
                <Trash2 className="size-3.5" /> Delete
              </MenuItem>
            </>
          )}
        </Menu>
      </Td>
    </tr>
  );
}

function ImportCsv({ onClose }: { onClose: () => void }) {
  const qc = useQueryClient();
  const [csv, setCsv] = useState("");
  const [result, setResult] = useState<ImportResult>();
  const run = useMutation({
    mutationFn: () => unwrap(api.POST("/subscribers/import", { body: { csv } })),
    onSuccess: (r) => {
      setResult(r);
      void qc.invalidateQueries({ queryKey: ["subscribers"] });
      void qc.invalidateQueries({ queryKey: ["subscriber-facets"] });
    },
  });
  const rows = csvRows(csv);
  const errors = result?.errors ?? [];
  return (
    <Dialog
      open
      onOpenChange={(v) => !v && onClose()}
      title="Import subscribers from CSV"
      description="One SIM per line. Existing IMSIs are updated (their keys, numbers and data networks), new ones added with the Open5GS defaults; lines with errors are skipped and listed."
      wide
      footer={
        <>
          <Button variant="ghost" onClick={onClose}>
            {result ? "Close" : "Cancel"}
          </Button>
          <Button variant="primary" disabled={rows === 0} loading={run.isPending} onClick={() => run.mutate()}>
            <Upload className="size-4" /> Import {rows > 0 ? `${rows} line${rows === 1 ? "" : "s"}` : ""}
          </Button>
        </>
      }
    >
      <div className="space-y-3">
        <div className="rounded-md border border-line bg-surface-2 px-3 py-2 text-[12.5px] text-fg-muted">
          Header: <span className="mono break-all text-fg">{CSV_HEADER}</span>
          <ul className="mt-1 list-disc space-y-0.5 pl-5">
            <li>
              <span className="mono">imsi</span>, <span className="mono">k</span>, <span className="mono">opc</span>: from the SIM sheet (K and OPc are 32 hex
              characters).
            </li>
            <li>
              <span className="mono">amf</span>: empty for 8000.
            </li>
            <li>
              <span className="mono">msisdn</span>: phone numbers separated by <span className="mono">;</span> (up to two), may be empty.
            </li>
            <li>
              <span className="mono">dnns</span>: data networks separated by <span className="mono">;</span>, e.g. <span className="mono">internet;ims</span>.
            </li>
            <li>
              <span className="mono">sst</span>, <span className="mono">sd</span>: the slice; empty means SST 1 without SD.
            </li>
          </ul>
          The files from Generate SIMs and Export CSV import as they are.
        </div>
        <div className="flex items-center gap-2">
          <label className="inline-flex cursor-pointer items-center gap-1.5 rounded-md border border-line px-2.5 py-1 text-xs font-medium hover:bg-surface-3">
            <FileUp className="size-3.5" /> Choose a file…
            <input
              type="file"
              accept=".csv,text/csv,text/plain"
              className="sr-only"
              onChange={(e) => {
                const file = e.target.files?.[0];
                if (file) void file.text().then(setCsv);
                setResult(undefined);
              }}
            />
          </label>
          <span className="text-[12px] text-fg-subtle">or paste below</span>
        </div>
        <Textarea
          className="mono h-48 text-[12.5px]"
          value={csv}
          spellCheck={false}
          placeholder={`${CSV_HEADER}\n001010000000001,00112233445566778899aabbccddeeff,ffeeddccbbaa99887766554433221100,8000,,internet,1,`}
          onChange={(e) => {
            setCsv(e.target.value);
            setResult(undefined);
          }}
        />
        <ErrorBox error={run.error} />
        {result && (
          <Callout tone={errors.length ? "warn" : "ok"} title={`${result.created} added, ${result.updated} updated${errors.length ? `, ${errors.length} skipped` : ""}`}>
            {errors.length > 0 && (
              <Table className="mt-1">
                <thead>
                  <tr>
                    <Th className="w-16">Line</Th>
                    <Th>Problem</Th>
                  </tr>
                </thead>
                <tbody>
                  {errors.map((e, i) => (
                    <tr key={i}>
                      <Td className="mono">{e.line}</Td>
                      <Td className="text-[12.5px] break-words">{e.message}</Td>
                    </tr>
                  ))}
                </tbody>
              </Table>
            )}
          </Callout>
        )}
      </div>
    </Dialog>
  );
}
