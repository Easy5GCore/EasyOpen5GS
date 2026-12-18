// A subscriber's live state, from the Open5GS info API through
// GET /core/ran/ues/{imsi}: attached (4G) or registered (5G), the serving
// radio and cell, since when, the security and each session's data network
// and address. Read-only; refreshed every 5 seconds.
import { Link } from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";
import { Activity, AlertTriangle } from "lucide-react";
import { api, unwrap } from "@/lib/api";
import {
  RAT,
  fmtBps,
  nullCiphering,
  plmnLabel,
  radioLabel,
  ratOf,
  wifiSourceTip,
  sinceTip,
  sliceLabel,
  sourcesDown,
  ueState,
  type RANRadio,
  type RANUE,
} from "@/lib/ran";
import { peiText } from "@/lib/labels";
import { fmtRelative } from "@/lib/utils";
import { Badge, Card, CardHeader, Dot, Empty, ErrorBox, Table, Td, Th, Tip } from "@/components/ui";
import { RatBadge } from "@/components/ran/parts";

export function LiveCard({ imsi }: { imsi: string }) {
  const q = useQuery({
    queryKey: ["core-ran-ue", imsi],
    queryFn: () => unwrap(api.GET("/core/ran/ues/{imsi}", { params: { path: { imsi } } })),
    refetchInterval: 5000,
  });
  const d = q.data;
  const down = sourcesDown(d);
  return (
    <Card className="min-w-0">
      <CardHeader
        title={
          <span className="flex items-center gap-2">
            <Activity className="size-4 text-accent" /> Live
          </span>
        }
        description={
          <>
            What the MME (4G) and AMF (5G) hold for this SIM now, with each session's address from the SMF. Read from the cores' info API every 5
            seconds{d ? `; updated ${fmtRelative(d.checked_at)}` : ""}.
          </>
        }
        actions={
          d && d.ues.length > 0 ? (
            <Badge tone="ok">
              <Dot tone="ok" pulse /> attached
            </Badge>
          ) : d ? (
            <Badge>not attached</Badge>
          ) : null
        }
      />
      <ErrorBox error={q.error} className="m-4" />
      {down.length > 0 && (
        <p className="flex items-start gap-1.5 border-b border-line px-4 py-2 text-[12px] text-warn">
          <AlertTriangle className="mt-0.5 size-3.5 shrink-0" />
          Partly unknown: {down.join("; ")}.
        </p>
      )}
      {d && !d.deployed && <Empty title="The core is not deployed">Deploy it in Core setup first.</Empty>}
      {d && d.deployed && d.ues.length === 0 && (
        <Empty title="Not attached now">
          Neither the MME nor the AMF holds a context for {imsi}: the phone is off, out of coverage, detached, or its attach was rejected (see
          Logs for this IMSI).
        </Empty>
      )}
      {d && d.ues.map((u) => <UEBlock key={u.rat} u={u} radios={d.radios} />)}
    </Card>
  );
}

function UEBlock({ u, radios }: { u: RANUE; radios: RANRadio[] }) {
  const rat = ratOf(u.rat);
  const r = RAT[rat];
  const st = ueState(u);
  const radio = radios.find((x) => x.rat === u.rat && x.id === u.radio_id);
  const wifi = rat === "wifi";
  const rows: { label: string; tip: string; value: React.ReactNode }[] = [
    {
      label: "State",
      tip: st.tip,
      value: (
        <span className="inline-flex items-center gap-1.5">
          <Dot tone={st.tone === "info" ? "ok" : st.tone} /> {st.word}
        </span>
      ),
    },
    {
      label: "Since",
      tip: sinceTip(u.since_source, "ue", r.core),
      value: u.since ? (
        <span>
          {fmtRelative(u.since)} <span className="text-fg-subtle">· {new Date(u.since).toLocaleString()}</span>
          {u.since_source === "nf_start" && <span className="text-fg-subtle"> (at most)</span>}
        </span>
      ) : (
        <span className="text-fg-subtle">—</span>
      ),
    },
    {
      label: r.radio,
      tip: `The ${r.radio} the UE's last ${rat === "5g" ? "NGAP" : "S1AP"} message came through: its name from its setup, its ID, and its SCTP address.`,
      value: radio ? (
        <Link to="/ran" className="hover:text-accent">
          {radioLabel(radio)} <span className="text-fg-subtle">· ID {radio.id} · {radio.address}</span>
        </Link>
      ) : u.radio_id ? (
        `ID ${u.radio_id}`
      ) : (
        <span className="text-fg-subtle">—</span>
      ),
    },
    {
      label: "Cell",
      tip:
        rat === "5g"
          ? "NR cell identity (36 bits: gNB ID then cell) and the tracking area of the last location report, with the PLMN (MCC-MNC)."
          : "E-UTRAN cell identity (28 bits: eNB ID then cell) and the tracking area of the last location report, with the PLMN (MCC-MNC).",
      value: (
        <span>
          {u.cell_id ? `${u.cell_id} (0x${u.cell_id.toString(16)})` : "—"} <span className="text-fg-subtle">· TAC {u.tac} · PLMN {plmnLabel(u.plmn)}</span>
          {u.located_at && <span className="text-fg-subtle"> · reported {fmtRelative(u.located_at)}</span>}
        </span>
      ),
    },
    {
      label: "UE-AMBR",
      tip: "The aggregate maximum bit rate the core enforces over all the UE's non-GBR sessions, uplink and downlink, from its subscription.",
      value: `↑ ${fmtBps(u.ambr_ul)} · ↓ ${fmtBps(u.ambr_dl)}`,
    },
  ];
  if (wifi) {
    // No radio, cell, TAC or AMBR: the phone is on Wi-Fi Calling.
    rows.splice(
      2,
      rows.length - 2,
      {
        label: "ePDG",
        tip: "The evolved packet data gateway the phone's IPsec tunnel ends on (SWu). It opened this session to the SMF over S2b, so there is no radio, cell or tracking area.",
        value: u.epdg ? u.epdg : <span className="text-fg-subtle">not in the core plan</span>,
      },
      {
        label: "Recognised by",
        tip: "How the core knew this session came from Wi-Fi Calling.",
        value: <span className="font-sans">{wifiSourceTip(u.wifi_source)}</span>,
      },
    );
  }
  if (rat === "5g") {
    rows.push(
      {
        label: "Security",
        tip: "NAS ciphering (nea0 to nea3) and integrity (nia1 to nia3) the AMF agreed with the UE. nea0 means no ciphering: Open5GS lists it first by default (AMF security.ciphering_order).",
        value: (
          <span className={nullCiphering(u.ciphering) ? "text-warn" : undefined}>
            {u.ciphering || "—"} / {u.integrity || "—"}
            {nullCiphering(u.ciphering) && " · no ciphering"}
          </span>
        ),
      },
      {
        label: "Device",
        tip: "The permanent equipment identifier the UE sent during registration: its IMEI (equipment serial number) or IMEISV (IMEI and software version).",
        value: peiText(u.pei) || <span className="text-fg-subtle">—</span>,
      },
      {
        label: "Slices",
        tip: "The allowed NSSAI: slices the AMF lets the UE use (SST, and SD when set).",
        value: u.slices.length ? u.slices.map((x) => sliceLabel(x.sst, x.sd)).join(", ") : <span className="text-fg-subtle">—</span>,
      },
    );
  }
  return (
    <div className="border-t border-line first:border-t-0">
      <div className="flex items-center gap-2 bg-surface-2/50 px-4 py-2">
        <RatBadge rat={u.rat} epdg={u.epdg} />
        <span className="text-[13px] font-medium">
          {wifi ? "Wi-Fi Calling · ePDG" : `${r.label} · ${r.core}`}
        </span>
        {u.activity && (
          <Tip content="The SMF's view of the UE's user plane: active (its tunnels to the radio are up), idle (released until it is paged or sends data), unknown (the SMF can't tell).">
            <span className="ml-auto cursor-default text-[12px] text-fg-muted">user plane {u.activity}</span>
          </Tip>
        )}
      </div>
      <dl className="grid gap-x-6 gap-y-2 px-4 py-3 text-[13px] sm:grid-cols-[7rem_minmax(0,1fr)]">
        {rows.map((x) => (
          <div key={x.label} className="contents">
            <Tip content={x.tip}>
              <dt className="cursor-default text-fg-muted">{x.label}</dt>
            </Tip>
            <dd className="mono min-w-0 break-all text-[12.5px]">{x.value}</dd>
          </div>
        ))}
      </dl>
      <Table>
        <thead>
          <tr>
            <Th>{rat === "5g" ? "DNN" : "APN"}</Th>
            <Th title={rat === "5g" ? "PDU session ID" : "EPS bearer ID of the default bearer"}>{rat === "5g" ? "PSI" : "EBI"}</Th>
            <Th>Address</Th>
            <Th title={rat === "5g" ? "5QI of the default QoS flow" : "QCI of the default bearer"}>{rat === "5g" ? "5QI" : "QCI"}</Th>
            {rat === "5g" && <Th className="hidden md:table-cell">Slice</Th>}
            <Th className="text-right">State</Th>
          </tr>
        </thead>
        <tbody>
          {u.sessions.length === 0 && (
            <tr>
              <Td colSpan={6} className="text-[12.5px] text-fg-subtle">
                No session: the UE is {rat === "5g" ? "registered" : "attached"} without data (or the SMF didn't answer).
              </Td>
            </tr>
          )}
          {u.sessions.map((x) => (
            <tr key={`${x.dnn}/${x.id}`}>
              <Td>
                <Badge tone={x.dnn.toLowerCase() === "ims" ? "info" : "neutral"}>{x.dnn || "—"}</Badge>
              </Td>
              <Td className="mono text-[12.5px] text-fg-muted">{x.id || "—"}</Td>
              <Td className="mono text-[12.5px]">
                {x.ipv4 || (!x.ipv6 && <span className="text-fg-subtle">—</span>)}
                {x.ipv6 && <span className={x.ipv4 ? "ml-2 text-fg-muted" : ""}>{x.ipv6}</span>}
              </Td>
              <Td className="mono text-[12.5px]">{x.qos || "—"}</Td>
              {rat === "5g" && <Td className="mono hidden text-[12.5px] text-fg-muted md:table-cell">{x.sst ? sliceLabel(x.sst, x.sd) : "—"}</Td>}
              <Td className="text-right text-[12.5px] text-fg-muted">{x.state || "—"}</Td>
            </tr>
          ))}
        </tbody>
      </Table>
    </div>
  );
}
