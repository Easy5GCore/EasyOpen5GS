// Radio access: the eNodeBs (4G, on the MME) and gNodeBs (5G, on the AMF)
// connected now, the phones on each, and what to set in a radio. Live data
// from the Open5GS info API (GET /core/ran), every 5 seconds.
import { Fragment, useState } from "react";
import { Link } from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";
import { AlertTriangle, Antenna, ChevronDown, ChevronRight, Radio, RadioTower, RefreshCw, Smartphone, Waypoints } from "lucide-react";
import { api, unwrap } from "@/lib/api";
import { useLiveQuery } from "@/lib/live";
import { useCan } from "@/lib/auth";
import {
  RAT,
  plmnLabel,
  radioHex,
  radioLabel,
  radioUEs,
  ratOf,
  sinceTip,
  sliceLabel,
  sourcesDown,
  tacLabel,
  ueIPs,
  ueState,
  wifiEPDG,
  wifiUEs,
  type RANRadio,
  type RANState,
  type RANUE,
} from "@/lib/ran";
import { has4G, has5G } from "@/lib/core";
import { servedPLMNs, tacLabel as plmnTACs } from "@/lib/plmn";
import { pei } from "@/lib/labels";
import { cn, fmtRelative } from "@/lib/utils";
import { Page } from "@/components/layout/AppShell";
import { Badge, Button, Callout, Card, CardHeader, Dot, Empty, ErrorBox, PageHeader, Segmented, Spinner, Table, Td, Th, Tip } from "@/components/ui";
import { KpiCard, N } from "@/components/overview/parts";
import { LiveState, RatBadge, Tag, useRAN } from "@/components/ran/parts";
import { RanBlockBanner } from "@/components/ran/RanBlock";
import { RanCard } from "@/routes/health";

type Tab = "radios" | "phones" | "connect";

export function RadioAccessPage() {
  const can = useCan();
  const ran = useRAN();
  const site = useQuery({ queryKey: ["core-site"], queryFn: () => unwrap(api.GET("/core/site")), enabled: can("config.read") });
  const status = useLiveQuery({ topic: "status:core", queryKey: ["core-status"], queryFn: () => unwrap(api.GET("/core/status")) });
  const [tab, setTab] = useState<Tab>("radios");
  const d = ran.data;
  const applied = site.data?.applied ?? undefined;
  const ct = applied?.core_type ?? "both";
  const down = sourcesDown(d);

  return (
    <Page>
      <PageHeader
        icon={<Antenna className="size-4.5" />}
        title="Radio access"
        description="The radios connected to this core (eNodeBs on the MME for 4G, gNodeBs on the AMF for 5G), the phones on each, and what to set in a radio. Read from the MME's, AMF's and SMF's info API every 5 seconds."
        actions={
          <Button onClick={() => void ran.refetch()} loading={ran.isFetching}>
            <RefreshCw className="size-3.5" /> Refresh
          </Button>
        }
      />
      <RanBlockBanner />
      <ErrorBox error={ran.error} className="mb-4" />
      {d && !d.deployed && (
        <Callout tone="info" title="The core is not deployed" className="mb-4">
          Radios connect once the MME or AMF runs: deploy the core in{" "}
          <Link to="/core" className="text-accent hover:underline">
            Core setup
          </Link>
          .
        </Callout>
      )}
      {down.length > 0 && (
        <Callout tone="warn" title="Some of the core didn't answer" className="mb-4">
          {down.join("; ")}. The figures below leave those out. The functions serve the info API on their metrics listener: check them on Health.
        </Callout>
      )}
      {d ? <Kpis d={d} ct={ct} /> : <Spinner />}

      <div className="my-4 flex justify-center">
        <Segmented<Tab>
          value={tab}
          onChange={setTab}
          options={[
            { value: "radios", label: <TabLabel icon={<RadioTower />} text="Connected radios" /> },
            { value: "phones", label: <TabLabel icon={<Smartphone />} text="Phones" />, disabled: !!d?.ues_hidden, title: d?.ues_hidden ? "Needs the subscribers.read permission" : undefined },
            { value: "connect", label: <TabLabel icon={<Waypoints />} text="How radios connect" /> },
          ]}
        />
      </div>

      {tab === "radios" && (d ? <RadiosTab d={d} ct={ct} /> : <TabLoading />)}
      {tab === "phones" && (d ? <PhonesTab d={d} /> : <TabLoading />)}
      {tab === "connect" && (
        <div className="space-y-4">
          {status.data ? <RanCard s={status.data} /> : <ErrorBox error={status.error} />}
          {applied && <RadioValues site={applied} status={status.data} />}
        </div>
      )}
    </Page>
  );
}

function TabLoading() {
  return (
    <Card>
      <div className="flex items-center justify-center gap-2 py-12 text-sm text-fg-muted">
        <Spinner /> Reading the MME, AMF and SMF…
      </div>
    </Card>
  );
}

function TabLabel({ icon, text }: { icon: React.ReactNode; text: string }) {
  return (
    <span className="inline-flex items-center gap-1.5 [&>svg]:size-3.5">
      {icon}
      {text}
    </span>
  );
}

function Kpis({ d, ct }: { d: RANState; ct: string }) {
  const radios = (rat: "4g" | "5g") => d.radios.filter((r) => r.rat === rat);
  const ues = (rat: "4g" | "5g") => d.ues.filter((u) => u.rat === rat);
  const e = radios("4g");
  const g = radios("5g");
  const u4 = ues("4g");
  const u5 = ues("5g");
  const uw = wifiUEs(d.ues);
  const sessions = d.dnns.reduce((a, x) => a + x.sessions, 0);
  return (
    <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
      <KpiCard
        label="4G radios"
        value={has4G(ct) ? e.length : "—"}
        sub={
          has4G(ct) ? (
            <>
              <N>{e.filter((r) => r.setup_ok).length}</N> set up · <N>{e.reduce((a, r) => a + r.ues, 0)}</N> {e.reduce((a, r) => a + r.ues, 0) === 1 ? "phone" : "phones"} connected
            </>
          ) : (
            "not part of this core"
          )
        }
        tip="eNodeBs with an S1 association to the MME (/enb-info). Set up = their S1 Setup succeeded; phones = UEs with a signalling connection through them now."
        icon={<Radio />}
        tone={has4G(ct) && e.length > 0 ? "ok" : "neutral"}
      />
      <KpiCard
        label="5G radios"
        value={has5G(ct) ? g.length : "—"}
        sub={
          has5G(ct) ? (
            <>
              <N>{g.filter((r) => r.setup_ok).length}</N> set up · <N>{g.reduce((a, r) => a + r.ues, 0)}</N> {g.reduce((a, r) => a + r.ues, 0) === 1 ? "phone" : "phones"} connected
            </>
          ) : (
            "not part of this core"
          )
        }
        tip="gNodeBs with an NG association to the AMF (/gnb-info). Set up = their NG Setup succeeded; phones = UEs with a signalling connection through them now."
        icon={<RadioTower />}
        tone={has5G(ct) && g.length > 0 ? "ok" : "neutral"}
      />
      <KpiCard
        label="Phones"
        value={d.ues_hidden ? "—" : u4.length + u5.length + uw.length}
        sub={
          d.ues_hidden ? (
            "needs subscribers.read"
          ) : (
            <>
              <N>{u4.length}</N> attached (4G) · <N>{u5.length}</N> registered (5G){uw.length > 0 && (
                <>
                  {" "}
                  · <N>{uw.length}</N> VoWiFi
                </>
              )}{" "}
              · <N>{[...u4, ...u5].filter((u) => u.connected).length}</N> connected
            </>
          )
        }
        tip="UEs the MME (4G) and AMF (5G) hold a context for (/ue-info), plus phones on Wi-Fi Calling (VoWiFi: a session at the SMF that came in through the ePDG, no radio). Connected = a signalling connection now; the others are idle and reached by paging."
        icon={<Smartphone />}
        tone={u4.length + u5.length + uw.length > 0 ? "ok" : "neutral"}
      />
      <KpiCard
        label="Data sessions"
        value={sessions}
        sub={
          <>
            {d.dnns.length ? d.dnns.map((x, i) => (
              <span key={x.dnn}>
                {i > 0 && " · "}
                {x.dnn} <N>{x.sessions}</N>
              </span>
            )) : "none"}
          </>
        }
        tip="PDN connections (4G) and PDU sessions (5G) the SMF holds now, per data network (/pdu-info)."
        icon={<Waypoints />}
        tone={sessions > 0 ? "ok" : "neutral"}
        to="/dnn"
      />
    </div>
  );
}

/* The radio table. On a wide card it is one grid whose columns are sized once for the whole table: the header and
 * every row are subgrids of it, and each row's groups (radio, connection, status) dissolve into it (display:
 * contents), so every field starts at the same place on every row whatever the length of an ID or an address, and
 * each column has its own header. On a narrow card (a phone) the groups stack instead and the tags carry their
 * labels. WIDE_* class strings are spelled out in full so Tailwind sees them. */
const TABLE_GRID =
  "overflow-x-auto @5xl:grid @5xl:grid-cols-[2.25rem_auto_auto_auto_auto_auto_auto_auto_minmax(min-content,1fr)_auto_auto_auto] @5xl:gap-x-3 @7xl:gap-x-5";
const ROW_GRID = "@5xl:col-span-full @5xl:grid @5xl:grid-cols-subgrid @5xl:items-center";
/** HEADED hides a tag's own label where a column header names the field. */
const HEADED = "@5xl:hidden";
/* The first column holds the row's left padding (a subgrid's padding lands in its edge tracks) and the chevron.
 * On a mid-width card the ID, hex ID and address get fixed minimum widths so the tags after them still line up; a
 * phone-width card lets them flow. */
const NARROW_ID = "@xl:min-w-[6.5rem] @5xl:min-w-0";
const NARROW_HEX = "@xl:min-w-[4.5rem] @5xl:min-w-0";
const NARROW_ADDR = "@xl:min-w-[10rem] @5xl:min-w-0";

/** RadioRow is one radio (or the ePDG) as a table row on a wide card and a stacked card on a narrow one. Each group
 * holds exactly its columns' cells, in order: radio = ID, hex ID, RAT, PLMN; link = address, SCTP, MME/AMF;
 * status = state, since. */
function RadioRow({
  open,
  onToggle,
  radio,
  link,
  areas,
  status,
  phones,
  children,
}: {
  open: boolean;
  onToggle: () => void;
  radio: React.ReactNode;
  link: React.ReactNode;
  areas: React.ReactNode;
  status: React.ReactNode;
  phones: number;
  children: React.ReactNode;
}) {
  return (
    <div className={cn("border-b border-line last:border-b-0", ROW_GRID, open && "bg-surface-2/40")}>
      <div
        role="button"
        tabIndex={0}
        aria-expanded={open}
        onClick={onToggle}
        onKeyDown={(e) => {
          if (e.key === "Enter" || e.key === " ") {
            e.preventDefault();
            onToggle();
          }
        }}
        className={cn(ROW_GRID, "relative cursor-pointer space-y-2.5 px-4 py-3 transition-colors hover:bg-surface-2/60 focus-visible:outline-2 focus-visible:-outline-offset-2 focus-visible:outline-focus @5xl:space-y-0")}
      >
        <span className="absolute top-3.5 right-4 text-fg-subtle @5xl:static">{open ? <ChevronDown className="size-4" /> : <ChevronRight className="size-4" />}</span>
        <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1.5 pr-6 @5xl:contents">{radio}</div>
        <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1.5 @5xl:contents">{link}</div>
        <div className="min-w-0 space-y-1.5">{areas}</div>
        <div className="flex flex-wrap items-center gap-x-2 gap-y-1 @5xl:contents">{status}</div>
        <div className="flex items-baseline gap-1.5 @5xl:block @5xl:text-right">
          <span className="text-lg font-semibold tabular-nums @5xl:text-base">{phones}</span>
          <span className="text-[12px] text-fg-subtle @5xl:hidden">{phones === 1 ? "phone" : "phones"}</span>
        </div>
      </div>
      {open && <div className="border-t border-line bg-surface-2/40 px-4 py-3 @5xl:col-span-full @5xl:pl-[3.25rem]">{children}</div>}
    </div>
  );
}

function RadiosTab({ d, ct }: { d: RANState; ct: string }) {
  const [open, setOpen] = useState<Set<string>>(new Set());
  const key = (r: RANRadio) => `${r.rat}/${r.id}/${r.address}`;
  const toggle = (k: string) =>
    setOpen((cur) => {
      const n = new Set(cur);
      if (n.has(k)) n.delete(k);
      else n.add(k);
      return n;
    });
  const wifi = wifiUEs(d.ues);
  const epdg = wifiEPDG(d.ues);
  if (d.radios.length === 0 && wifi.length === 0) {
    return (
      <Card>
        <Empty icon={<Antenna className="size-6" />} title="No radio connected">
          {has4G(ct) && has5G(ct)
            ? "No eNodeB has an S1 association with the MME and no gNodeB an NG association with the AMF."
            : has5G(ct)
              ? "No gNodeB has an NG association with the AMF."
              : "No eNodeB has an S1 association with the MME."}{" "}
          The How radios connect tab lists the addresses and values to set in a radio.
        </Empty>
      </Card>
    );
  }
  const radios = [...d.radios].sort((a, b) => (a.rat === b.rat ? a.id - b.id : a.rat === "4g" ? -1 : 1));
  const cores = [has4G(ct) && "MME", has5G(ct) && "AMF"].filter(Boolean).join(" / ") || "MME / AMF";
  return (
    <Card className="@container overflow-hidden">
      <CardHeader
        title="Connected radios"
        description="Each radio's identity from its S1/NG Setup, where it connects from, the tracking areas and slices it serves, and the phones on it now. Open a row to list its phones."
        actions={
          <>
            <Badge>
              <N>{radios.length}</N> {radios.length === 1 ? "radio" : "radios"}
            </Badge>
            {wifi.length > 0 && <Badge tone="violet">ePDG</Badge>}
          </>
        }
      />
      <div className={TABLE_GRID}>
        <div className={cn(ROW_GRID, "hidden border-b border-line bg-surface-2 px-4 py-2 whitespace-nowrap")}>
          <span />
          <span className="label-caps @5xl:col-span-2">Radio</span>
          <span className="label-caps">RAT</span>
          <span className="label-caps">PLMN</span>
          <span className="label-caps">Address</span>
          <span className="label-caps">SCTP</span>
          <span className="label-caps">{cores}</span>
          <span className="label-caps">Tracking areas</span>
          <span className="label-caps @5xl:col-span-2">Status</span>
          <span className="label-caps text-right">Phones</span>
        </div>
        {radios.map((r) => {
          const k = key(r);
          const rt = ratOf(r.rat);
          const rr = RAT[rt];
          const nf = r.rat === "5g" ? "NG" : "S1";
          const mine = radioUEs(r, d.ues);
          const idTip = `The ${rr.radio} ID from the Global ${r.rat === "5g" ? "gNB" : "eNB"} ID in its ${nf} Setup Request: decimal, then hex.`;
          return (
            <RadioRow
              key={k}
              open={open.has(k)}
              onToggle={() => toggle(k)}
              phones={r.ues}
              radio={
                <>
                  <Tip content={idTip}>
                    <span className={cn("cursor-default text-[14px] font-semibold whitespace-nowrap", NARROW_ID)}>{radioLabel(r)}</span>
                  </Tip>
                  <Tip content={idTip}>
                    <span className={cn("mono cursor-default text-[12px] text-fg-subtle", NARROW_HEX)}>{radioHex(r)}</span>
                  </Tip>
                  <span className="justify-self-start">
                    <RatBadge rat={r.rat} />
                  </span>
                  <Tag kind="plmn" label="PLMN" labelClassName={HEADED} value={plmnLabel(r.plmn)} tip="PLMN (MCC-MNC) of the Global RAN node ID." className="justify-self-start" />
                </>
              }
              link={
                <>
                  <p className={cn("mono text-[12.5px] whitespace-nowrap", NARROW_ADDR)}>
                    {r.address}
                    <span className="text-fg-subtle">:{r.port || "—"}</span>
                  </p>
                  <Tag kind="streams" label="SCTP" labelClassName={HEADED} value={`${r.streams} streams`} tip="SCTP outbound streams the association negotiated." className="justify-self-start" />
                  {r.core ? (
                    <Tag kind="core" label={rr.core} labelClassName={HEADED} value={r.core} tip={`The ${rr.core} name the core gave in its ${nf} Setup Response.`} className="justify-self-start" />
                  ) : (
                    <span className="text-[12.5px] text-fg-subtle">—</span>
                  )}
                </>
              }
              areas={
                r.tas.length === 0 ? (
                  <span className="text-[12.5px] text-fg-subtle">none sent</span>
                ) : (
                  r.tas.map((t) => (
                    <div key={t.tac} className="flex flex-wrap gap-1.5">
                      <Tag kind="tac" label="TAC" value={tacLabel(t.tac, rt)} tip="Tracking area code the radio serves, decimal and hex." />
                      {t.plmns.map((p) => (
                        <Fragment key={p.plmn}>
                          {p.plmn !== r.plmn && <Tag kind="plmn" label="PLMN" value={plmnLabel(p.plmn)} tip="A PLMN broadcast in this tracking area." />}
                          {p.slices.map((x) => (
                            <Tag key={`${x.sst}/${x.sd}`} kind="slice" label="Slice" value={sliceLabel(x.sst, x.sd)} tip="S-NSSAI the radio supports here: SST (slice type), then SD (differentiator) when set." />
                          ))}
                        </Fragment>
                      ))}
                    </div>
                  ))
                )
              }
              status={
                <>
                  <Tip
                    content={
                      r.setup_ok
                        ? `The ${rr.radio}'s ${nf} Setup succeeded: the ${rr.core} accepted its PLMN and tracking areas.`
                        : `The SCTP association is up but the ${nf} Setup didn't succeed: usually a PLMN or TAC the ${rr.core} doesn't serve (compare with How radios connect), or the setup is still running.`
                    }
                  >
                    <span className="cursor-default justify-self-start">
                      <Badge tone={r.setup_ok ? "ok" : "warn"}>
                        <Dot tone={r.setup_ok ? "ok" : "warn"} /> {r.setup_ok ? "set up" : "not set up"}
                      </Badge>
                    </span>
                  </Tip>
                  <Tip content={r.since ? `${new Date(r.since).toLocaleString()}. ${sinceTip(r.since_source, "radio", rr.core)}` : sinceTip("", "radio", rr.core)}>
                    <span className="cursor-default text-[12px] whitespace-nowrap text-fg-muted">
                      {r.since ? fmtRelative(r.since) : "—"}
                      {r.since_source === "nf_start" && " (at most)"}
                    </span>
                  </Tip>
                </>
              }
            >
              {d.ues_hidden ? (
                <p className="text-[12.5px] text-fg-subtle">Listing phones needs the subscribers.read permission.</p>
              ) : mine.length === 0 ? (
                <p className="text-[12.5px] text-fg-subtle">No phone has this {rr.radio} as its last radio. Idle phones keep the radio they last used.</p>
              ) : (
                <UETable ues={mine} compact />
              )}
            </RadioRow>
          );
        })}
        {wifi.length > 0 && (
          <RadioRow
            open={open.has("wifi")}
            onToggle={() => toggle("wifi")}
            phones={wifi.length}
            radio={
              <>
                <Tip content="Not a radio: the evolved packet data gateway Wi-Fi Calling phones reach the core through (IPsec on SWu from the phone, GTP-C on S2b to the SMF). Its phones have no eNodeB or gNodeB.">
                  <span className={cn("cursor-default text-[14px] font-semibold", NARROW_ID)}>ePDG</span>
                </Tip>
                <span className={NARROW_HEX} />
                <span className="justify-self-start">
                  <RatBadge rat="wifi" epdg={epdg} />
                </span>
                <span className="hidden @5xl:block" />
              </>
            }
            link={
              <>
                {epdg ? (
                  <Tip content="The ePDG's address from the core plan.">
                    <p className={cn("mono cursor-default text-[12.5px] whitespace-nowrap", NARROW_ADDR)}>{epdg}</p>
                  </Tip>
                ) : (
                  <span className="hidden @5xl:block" />
                )}
                <Tip content="Where the sessions come from: the ePDG opens them to the SMF over S2b (GTP-C), so there is no SCTP association to the MME or AMF.">
                  <span className="cursor-default text-[12.5px] whitespace-nowrap text-fg-muted @5xl:col-span-2">S2b to the SMF · no radio</span>
                </Tip>
              </>
            }
            areas={<span className="text-[12.5px] text-fg-subtle">—</span>}
            status={
              <>
                <Tip content="There is no S1/NG Setup for the ePDG; the phones' sessions at the SMF are what show it is in use.">
                  <span className="cursor-default justify-self-start">
                    <Badge tone="violet">
                      <Dot tone="violet" /> in use
                    </Badge>
                  </span>
                </Tip>
                <span className="hidden @5xl:block" />
              </>
            }
          >
            {d.ues_hidden ? <p className="text-[12.5px] text-fg-subtle">Listing phones needs the subscribers.read permission.</p> : <UETable ues={wifi} compact />}
          </RadioRow>
        )}
      </div>
    </Card>
  );
}

function PhonesTab({ d }: { d: RANState }) {
  if (d.ues.length === 0) {
    return (
      <Card>
        <Empty icon={<Smartphone className="size-6" />} title="No phone attached">
          Neither the MME nor the AMF holds a UE context now, and no session came in through the ePDG.
        </Empty>
      </Card>
    );
  }
  return (
    <Card>
      <CardHeader
        title="Phones"
        description="Every UE the MME (4G) or AMF (5G) holds a context for, with its serving radio and the address of each session (from the SMF). A phone on 4G and 5G at once has two rows; a phone on Wi-Fi Calling (VoWiFi) has a row with no radio."
      />
      <UETable ues={d.ues} radios={d.radios} />
    </Card>
  );
}

function UETable({ ues, radios, compact }: { ues: RANUE[]; radios?: RANRadio[]; compact?: boolean }) {
  return (
    <Table>
      <thead>
        <tr>
          <Th>IMSI</Th>
          <Th>State</Th>
          {!compact && <Th>Radio</Th>}
          <Th className="hidden md:table-cell">Cell · TAC</Th>
          <Th>Sessions</Th>
        </tr>
      </thead>
      <tbody>
        {ues.map((u) => {
          const radio = radios?.find((r) => r.rat === u.rat && r.id === u.radio_id);
          const st = ueState(u);
          return (
            <tr key={`${u.rat}/${u.imsi}`}>
              <Td className="mono whitespace-nowrap text-[12.5px]">
                <Link to="/subscribers/$imsi" params={{ imsi: u.imsi }} className="hover:text-accent">
                  {u.imsi}
                </Link>
                {u.pei && <Pei raw={u.pei} />}
              </Td>
              <Td className="whitespace-nowrap">
                <LiveState ues={[u]} />
                {st.tone === "warn" && <AlertTriangle className="ml-1 inline size-3.5 text-warn" />}
              </Td>
              {!compact && (
                <Td className="text-[12.5px]">
                  {radio ? radioLabel(radio) : u.radio_id ? `ID ${u.radio_id}` : <span className="text-fg-subtle">—</span>}
                  {radio && <p className="mono text-[11px] text-fg-subtle">{radio.address}</p>}
                </Td>
              )}
              <Td className="mono hidden text-[12.5px] text-fg-muted md:table-cell">
                {u.cell_id ? `0x${u.cell_id.toString(16)}` : "—"} · {u.tac || "—"}
              </Td>
              <Td className="text-[12.5px]">
                {u.sessions.length === 0 && <span className="text-fg-subtle">none</span>}
                <div className="flex flex-col gap-0.5">
                  {ueIPs(u).map((x) => (
                    <span key={`${x.dnn}/${x.ip}`} className="inline-flex items-center gap-1.5">
                      <Badge tone={x.dnn.toLowerCase() === "ims" ? "info" : "neutral"}>{x.dnn}</Badge>
                      <span className="mono">{x.ip}</span>
                    </span>
                  ))}
                  {u.sessions
                    .filter((x) => !x.ipv4 && !x.ipv6)
                    .map((x) => (
                      <span key={`${x.dnn}/${x.id}`} className="inline-flex items-center gap-1.5">
                        <Badge>{x.dnn}</Badge>
                        <span className="text-fg-subtle">address not reported</span>
                      </span>
                    ))}
                </div>
              </Td>
            </tr>
          );
        })}
      </tbody>
    </Table>
  );
}

type Site = NonNullable<import("@/lib/api").CoreState["applied"]>;
type Status = import("@/lib/api").Schemas["CoreStatus"];

/** RadioValues lists what to type into a radio's configuration. */
function RadioValues({ site, status }: { site: Site; status?: Status }) {
  const id = site.identity;
  const listen = (nf: string, role: string) =>
    status?.nfs.find((n) => n.nf === nf)?.listeners?.find((l) => l.role === role);
  const s1 = listen("mme", "s1ap");
  const n2 = listen("amf", "ngap");
  const rows: { label: string; tip: string; value: string; show: boolean }[] = [
    {
      label: "PLMN (MCC / MNC)",
      tip: "Mobile country code and mobile network code the radio broadcasts and puts in its Global eNB/gNB ID. Must match exactly, MNC length included (01 and 001 differ).",
      value: `${id.mcc} / ${id.mnc}`,
      show: true,
    },
    {
      label: "Tracking area codes",
      tip: "TACs the MME/AMF serve. A radio broadcasting another TAC fails its S1/NG Setup (Unknown PLMN or TAC).",
      value: (id.tacs ?? []).join(", ") || "—",
      show: true,
    },
    {
      label: "Additional PLMNs",
      tip: "More PLMNs the MME and AMF serve (Core setup, Additional PLMNs): a radio may broadcast them in its PLMN list with these TACs. No IMS on them.",
      value: servedPLMNs(site)
        .filter((p) => !p.primary)
        .map((p) => `${p.mcc} / ${p.mnc} (${plmnTACs(p)})`)
        .join(", "),
      show: (id.extra_plmns ?? []).length > 0,
    },
    {
      label: "MME address (S1-MME)",
      tip: "Where eNodeBs open their SCTP association for S1AP, port 36412.",
      value: s1 ? `${s1.address} SCTP ${s1.port}` : "—",
      show: has4G(site.core_type),
    },
    {
      label: "AMF address (N2)",
      tip: "Where gNodeBs open their SCTP association for NGAP, port 38412.",
      value: n2 ? `${n2.address} SCTP ${n2.port}` : "—",
      show: has5G(site.core_type),
    },
    {
      label: "Slices (S-NSSAI)",
      tip: "Slices the AMF serves; a gNodeB lists the ones it supports per tracking area. SST 1 = eMBB; SD optional.",
      value: (id.slices ?? []).map((x) => sliceLabel(x.sst, x.sd)).join(", ") || "—",
      show: has5G(site.core_type),
    },
    {
      label: "MME group ID / code",
      tip: "The MME's GUMMEI parts (MMEGI, MMEC); some eNodeBs ask for them.",
      value: `${id.mme_gid} / ${id.mme_code}`,
      show: has4G(site.core_type),
    },
    {
      label: "AMF region / set / pointer",
      tip: "The AMF's GUAMI parts; gNodeBs learn them in the NG Setup Response.",
      value: `${id.amf_region} / ${id.amf_set} / ${id.amf_pointer}`,
      show: has5G(site.core_type),
    },
    {
      label: "Network name",
      tip: "Full and short network names the core sends phones (shown on the phone's status bar).",
      value: [id.network_full, id.network_short].filter(Boolean).join(" / ") || "—",
      show: true,
    },
  ];
  return (
    <Card>
      <CardHeader
        title="Values for the radio"
        description={
          <>
            What to type into an eNodeB's or gNodeB's core settings, from the core in force. Change them in{" "}
            <Link to="/core" className="text-accent hover:underline">
              Core setup
            </Link>
            ; radios need the same values or their S1/NG Setup fails.
          </>
        }
      />
      <dl className="grid gap-x-6 gap-y-2 px-4 py-3 text-[13px] sm:grid-cols-[13rem_minmax(0,1fr)]">
        {rows
          .filter((r) => r.show)
          .map((r) => (
            <div key={r.label} className="contents">
              <Tip content={r.tip}>
                <dt className={cn("cursor-default text-fg-muted")}>{r.label}</dt>
              </Tip>
              <dd className="mono min-w-0 break-all">{r.value}</dd>
            </div>
          ))}
      </dl>
      <p className="flex items-center gap-1.5 border-t border-line px-4 py-2 text-[12px] text-fg-muted">
        <Dot tone="info" /> Time: radios need accurate time; the{" "}
        <Link to="/config/$component" params={{ component: "chrony" }} className="text-accent hover:underline">
          Chrony
        </Link>{" "}
        page sets whether this host serves NTP to them.
      </p>
    </Card>
  );
}

/** Pei is the phone's equipment identity under its IMSI: the bare number,
 * with its kind (IMEISV, IMEI) in words instead of the "imeisv-" prefix. */
function Pei({ raw }: { raw: string }) {
  const p = pei(raw);
  if (!p) return null;
  return (
    <p
      className="text-[11px] text-fg-subtle"
      title={
        p.kind === "IMEISV"
          ? "IMEISV: the phone's IMEI (its equipment serial number) and software version, as it sent them"
          : p.kind === "IMEI"
            ? "IMEI: the phone's equipment serial number, as it sent it"
            : "The equipment identity the phone sent"
      }
    >
      {p.kind && <span className="font-sans">{p.kind} </span>}
      {p.value}
    </p>
  );
}
