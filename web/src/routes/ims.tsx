// IMS & voice: this core next to EasyIMS, the mirror of EasyIMS's Packet
// core page. Status (live: IMS sessions, Rx, BGP), EasyIMS's core
// requirements as a live checklist, and the settings (the core plan's ims
// sub-document, GET /core/ims), reviewed and deployed like Core setup.
import { useMemo, useState } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { useQuery } from "@tanstack/react-query";
import { toast } from "sonner";
import {
  CheckCircle2,
  ChevronDown,
  ChevronRight,
  CircleDashed,
  CircleMinus,
  ClipboardCopy,
  Download,
  ListChecks,
  Phone,
  Play,
  Rocket,
  Save,
  Settings2,
  ShieldCheck,
  TriangleAlert,
  Undo2,
  XCircle,
} from "lucide-react";
import { api, unwrap } from "@/lib/api";
import { useLiveQuery } from "@/lib/live";
import { useCan } from "@/lib/auth";
import { checkCounts, checkWord, checklistMarkdown, imsChecklist, type CheckState, type IMSCheck } from "@/lib/imscheck";
import { sourcesDown } from "@/lib/ran";
import { cn, fmtDuration, fmtRelative } from "@/lib/utils";
import { Page } from "@/components/layout/AppShell";
import { Badge, Button, Callout, Card, CardHeader, Confirm, Dot, Empty, ErrorBox, PageActionBar, PageHeader, Segmented, Spinner, Table, Td, Th, Tip } from "@/components/ui";
import { Cell, N, Split, SplitCard } from "@/components/overview/parts";
import { HistoryButton } from "@/components/history/SettingsHistory";
import { ImsStep } from "@/components/core/ImsStep";
import { DeployStep, ProblemList, ReviewStep } from "@/components/core/CoreDeploy";
import { useCoreDraft } from "@/components/core/useCoreDraft";
import { IMSLinkBadge, IMSLinkPanel } from "@/components/ims/LinkPanel";
import { RatBadge, useRAN } from "@/components/ran/parts";

type Tab = "status" | "checklist" | "settings" | "review" | "deploy";

export function IMSVoicePage() {
  const can = useCan();
  const navigate = useNavigate();
  const c = useCoreDraft();
  const ran = useRAN();
  const imsq = useLiveQuery({ topic: "status:core-ims", queryKey: ["core-ims"], queryFn: () => unwrap(api.GET("/core/ims")) });
  const status = useLiveQuery({ topic: "status:core", queryKey: ["core-status"], queryFn: () => unwrap(api.GET("/core/status")) });
  const facets = useQuery({
    queryKey: ["subscriber-facets"],
    queryFn: () => unwrap(api.GET("/subscribers/facets")),
    enabled: can("subscribers.read"),
    retry: false,
  });
  const [tab, setTab] = useState<Tab>("status");
  const [toReview, setToReview] = useState(false);

  const st = c.st.data;
  const applied = st?.applied ?? undefined;
  const checks = useMemo(
    () =>
      imsChecklist({
        applied: applied?.ims,
        site: applied,
        view: imsq.data?.view,
        status: status.data,
        ran: ran.data,
        withIMS: facets.data?.with_ims,
        subscribers: facets.data?.total,
      }),
    [applied, imsq.data, status.data, ran.data, facets.data],
  );

  if (!c.work || !st) {
    return (
      <Page>
        <ErrorBox error={c.st.error} />
        {!c.st.error && <Spinner />}
      </Page>
    );
  }
  const problems = st.problems ?? [];
  const imsProblems = problems.filter((p) => p.field.startsWith("ims") || p.field.startsWith("dnns"));
  const review = async () => {
    setToReview(true);
    const ok = await c.saveNow();
    setToReview(false);
    if (ok) setTab("review");
  };
  const goStep = (s: string) => (s === "ims" ? setTab("settings") : s === "dnns" ? void navigate({ to: "/dnn" }) : void navigate({ to: "/core" }));
  const counts = checkCounts(checks);
  const managed = applied?.ims?.managed_by;

  return (
    <Page>
      <PageHeader
        icon={<Phone className="size-4.5" />}
        title="IMS & voice"
        description="Connect this core to EasyIMS for VoLTE and VoNR. EasyOpen5GS sets its own side (the ims and xcap data networks, the P-CSCF handed to phones, Rx, N5, BGP and DNS) and checks EasyIMS's requirements from here. Changes go to the core draft; nothing is live until you deploy."
        actions={
          <div className="flex items-center gap-2">
            {/* L4: the "linked" badge (components/ims/LinkPanel.tsx). */}
            <IMSLinkBadge managedBy={managed} />
            <HistoryButton kind="core" />
          </div>
        }
      />
      <ErrorBox error={c.save.error} className="mb-4" />
      {imsProblems.length > 0 && (tab === "settings" || tab === "status") && (
        <Callout tone={imsProblems.some((p) => p.severity === "error") ? "warn" : "info"} title="The saved draft has problems here" className="mb-4">
          <ProblemList problems={imsProblems} goStep={goStep} />
        </Callout>
      )}
      <div className="mb-4 flex justify-center">
        <Segmented<Tab>
          value={tab}
          onChange={(t) => (t === "review" ? void review() : setTab(t))}
          options={[
            { value: "status", label: <TabLabel icon={<Phone />} text="Status" /> },
            {
              value: "checklist",
              label: (
                <TabLabel
                  icon={<ListChecks />}
                  text={`EasyIMS checklist${counts.action + counts.warn ? ` · ${counts.action + counts.warn}` : ""}`}
                />
              ),
            },
            { value: "settings", label: <TabLabel icon={<Settings2 />} text="Settings" /> },
            { value: "review", label: <TabLabel icon={<ShieldCheck />} text="Review" />, disabled: !c.writable },
            { value: "deploy", label: <TabLabel icon={<Rocket />} text="Deploy" />, disabled: !c.jobId, title: c.jobId ? undefined : "Starts from Review" },
          ]}
        />
      </div>

      {/* L4: link status, pairing and approvals (components/ims/LinkPanel.tsx); brings its own mb-4. */}
      {tab === "status" && <IMSLinkPanel managedBy={managed} onSettings={() => setTab("settings")} />}
      {tab === "status" && <StatusTab applied={applied} imsq={imsq.data} status={status.data} ran={ran.data} checks={checks} onChecklist={() => setTab("checklist")} />}
      {tab === "checklist" && <Checklist checks={checks} deployed={st.deployed} />}
      {tab === "settings" && (
        <fieldset disabled={!c.writable} className="min-w-0">
          <ImsStep site={c.work} set={c.set} problems={problems} facts={c.facts} writable={c.writable} />
        </fieldset>
      )}
      {tab === "review" && (
        <ReviewStep
          canDeploy={c.writable && c.missing.length === 0}
          deploying={c.deploy.isPending}
          onDeploy={(ack, overwrite) => c.deploy.mutate({ ack, overwrite }, { onSuccess: () => setTab("deploy") })}
          error={c.deploy.error}
          goStep={goStep}
          deployed={st.deployed}
        />
      )}
      {tab === "deploy" && <DeployStep jobId={c.jobId} onBack={() => void review()} />}

      <PageActionBar>
        {st.deployed ? <Badge tone="ok">deployed</Badge> : <Badge>not deployed</Badge>}
        {applied?.ims?.enabled ? <Badge tone="accent">IMS on</Badge> : <Badge>IMS off</Badge>}
        {!c.writable && <Badge>read-only</Badge>}
        {c.dirty && (
          <Badge tone="warn">
            <Dot tone="warn" /> unsaved changes
          </Badge>
        )}
        {c.writable && c.dirty && (
          <Button variant="ghost" size="sm" onClick={c.discard} disabled={c.save.isPending}>
            <Undo2 className="size-3.5" /> Discard
          </Button>
        )}
        {c.writable && (
          <Button
            variant="outline"
            size="sm"
            disabled={!c.unsaved}
            loading={c.save.isPending && !toReview}
            onClick={() => c.save.mutate(c.work!, { onSuccess: () => toast.success("Draft saved. Deploy to make it live.") })}
          >
            <Save className="size-3.5" /> Save draft
          </Button>
        )}
        {c.writable && (
          <Button variant="primary" size="sm" disabled={c.deploy.isPending || tab === "review"} loading={toReview} onClick={() => void review()}>
            <Play className="size-3.5" /> Review & deploy
          </Button>
        )}
      </PageActionBar>
      <Confirm
        open={c.blocker.status === "blocked"}
        onOpenChange={(v) => !v && c.blocker.reset?.()}
        title="Leave without saving?"
        confirmLabel="Discard changes"
        danger
        onConfirm={() => c.blocker.proceed?.()}
      >
        Your IMS settings are not saved and will be lost.
      </Confirm>
    </Page>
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

type Site = NonNullable<import("@/lib/api").CoreState["applied"]>;
type IMSState = import("@/lib/api").Schemas["CoreIMSState"];
type Status = import("@/lib/api").Schemas["CoreStatus"];
type RAN = import("@/lib/ran").RANState;

function StatusTab({
  applied,
  imsq,
  status,
  ran,
  checks,
  onChecklist,
}: {
  applied?: Site;
  imsq?: IMSState;
  status?: Status;
  ran?: RAN;
  checks: IMSCheck[];
  onChecklist: () => void;
}) {
  const ims = applied?.ims;
  const on = !!ims?.enabled;
  const dnnName = ims?.dnn || "ims";
  const live = (name: string) => ran?.dnns.find((d) => d.dnn.toLowerCase() === name.toLowerCase());
  const imsLive = live(dnnName);
  const xcapLive = live("xcap");
  const view = imsq?.view;
  const nbs = status?.bgp.neighbors ?? [];
  const imsNb = ims?.bgp ? nbs.find((n) => n.address === ims.bgp?.address) : undefined;
  const d = status?.diameter;
  const counts = checkCounts(checks);
  const phones = (ran?.ues ?? []).filter((u) => u.sessions.some((s) => s.dnn.toLowerCase() === dnnName.toLowerCase()));
  const ranDown = sourcesDown(ran);

  if (!applied) {
    return (
      <Card>
        <Empty icon={<Phone className="size-6" />} title="The core is not deployed">
          Set the EasyIMS side under Settings, then deploy.
        </Empty>
      </Card>
    );
  }
  return (
    <div className="space-y-4">
      {!on && (
        <Callout tone="info" title="EasyIMS settings are off in the core in force">
          The core runs without IMS: no ims data network handed out with a P-CSCF, no Rx peer, no N5. Turn them on under Settings and deploy; EasyIMS
          can also set them through the API.
        </Callout>
      )}
      <SplitCard
        icon={<Phone />}
        title="Core status for IMS"
        badge={
          <Tip content="EasyIMS's core requirements, checked against the core in force: met, needing action here, or to check outside the core.">
            <button type="button" onClick={onChecklist} className="cursor-pointer">
              <Badge tone={counts.action ? "warn" : counts.warn ? "warn" : "ok"}>
                {counts.met} met · {counts.action + counts.warn} to fix · {counts.manual} outside the core
              </Badge>
            </button>
          </Tip>
        }
        link={<span className="text-[12px] text-fg-muted">{ran ? `updated ${fmtRelative(ran.checked_at)}` : ""}</span>}
      >
        <Split className="grid-cols-2 lg:grid-cols-3 xl:grid-cols-6">
          <Cell
            label="IMS sessions"
            value={imsLive?.sessions ?? (ran && !ranDown.length ? 0 : "—")}
            sub={
              imsLive ? (
                <>
                  4G <N>{imsLive.sessions_4g}</N> · 5G <N>{imsLive.sessions_5g}</N>
                </>
              ) : (
                `on ${dnnName}`
              )
            }
            tip={`PDN connections (4G) and PDU sessions (5G) on the ${dnnName} data network the SMF holds now: phones that can register with EasyIMS.`}
            tone={imsLive?.sessions ? "ok" : "neutral"}
          />
          <Cell
            label="XCAP sessions"
            value={xcapLive?.sessions ?? (ran && !ranDown.length ? 0 : "—")}
            sub="Ut, supplementary services"
            tip="Sessions on the xcap data network now: phones reaching EasyIMS's XCAP server for call settings (iPhones keep one open)."
          />
          <Cell
            label="P-CSCF handed out"
            value={on ? (ims?.pcscf ?? []).length : "—"}
            sub={<span className="mono">{on ? (ims?.pcscf ?? []).join(", ") || "none" : "IMS off"}</span>}
            tip="The P-CSCF addresses the SMF gives phones on the IMS data network (PCO in 4G, NAS in 5G): where they send SIP REGISTER."
            tone={on && (ims?.pcscf ?? []).length ? "ok" : "neutral"}
          />
          <Cell
            label="Rx requests"
            value={d && d.rx_aar >= 0 ? d.rx_aar : "—"}
            sub={d && d.rx_aar_errors > 0 ? <N tone="warn">{d.rx_aar_errors} failed</N> : "since the PCRF started"}
            tip="Rx AA-Requests from EasyIMS's P-CSCF to the PCRF (rx_rx_aar): one per call leg that asks for a voice or video bearer. 0 until the first VoLTE call."
            muted={!d || d.rx_aar < 0}
          />
          <Cell
            label="Policy pushes"
            value={d && d.gx_rar >= 0 ? d.gx_rar : "—"}
            sub="PCRF to SMF (Gx RAR)"
            tip="Gx Re-Auth-Requests the PCRF sent the SMF since it started (gx_tx_rar): a voice bearer added or removed in a running session after an Rx request."
            muted={!d || d.gx_rar < 0}
          />
          <Cell
            label="BGP to EasyIMS"
            value={imsNb ? imsNb.state : ims?.bgp ? "—" : "none"}
            sub={
              imsNb ? (
                <>
                  up {fmtDuration(imsNb.up_ms / 1000)} · <N>{imsNb.sent}</N> pools sent
                </>
              ) : ims?.bgp ? (
                <span className="mono">{ims.bgp.address}</span>
              ) : (
                "no neighbour set"
              )
            }
            tip="The BGP session that announces the UE pools to EasyIMS, so its replies reach phones without NAT. Established = up; Active/Connect/Idle = not."
            tone={imsNb ? (imsNb.state === "Established" ? "ok" : "warn") : "neutral"}
          />
        </Split>
      </SplitCard>

      {view && (
        <Card>
          <CardHeader
            title="This side of the connection"
            description="What EasyIMS sets on its side for this core: from the core in force and this host. EasyIMS's Packet core page asks for the same values."
          />
          <dl className="divide-y divide-line text-[13px]">
            <KV label="P-CSCF address (for the SMF)" tip="EasyIMS's P-CSCF, as the SMF hands it to phones." value={on ? (ims?.pcscf ?? []).join(", ") || "—" : "—"} />
            <KV label="P-CSCF Diameter identity" tip="The P-CSCF the PCRF accepts as Rx peer." value={on && ims?.pcscf_identity ? `${ims.pcscf_identity}:${ims.pcscf_port}` : "—"} />
            <KV
              label="Rx peer (PCRF)"
              tip="Where EasyIMS's P-CSCF opens Diameter Rx: the PCRF's identity and listener. In L2 mode it listens host-locally and connects out to the P-CSCF."
              value={view.pcrf_identity ? `${view.pcrf_identity} · ${view.pcrf_address || "—"}:${view.pcrf_port}${view.pcrf_reachable ? "" : " (connects out)"}` : "—"}
            />
            <KV label="Rx realm" tip="The core's Diameter realm: the P-CSCF's Destination-Realm for Rx." value={view.realm || "—"} />
            <KV
              label="N5 (SCP)"
              tip="Where EasyIMS's P-CSCF reaches the PCF (Npcf_PolicyAuthorization) through the SCP, for 5G voice QoS."
              value={view.scp_name ? `${view.scp_name} · ${view.scp_address || "—"}${view.scp_reachable ? "" : " (host-local)"}` : "—"}
            />
            <KV label="UE pools announced" tip="The UE pools this core announces over BGP; EasyIMS routes replies to phones through them." value={(view.announced ?? []).join(", ") || "—"} />
            <KV label="BGP" tip="This core's AS and the address EasyIMS's BGP session comes to." value={view.local_asn ? `AS ${view.local_asn} · ${view.peer_address || "—"}` : "off"} />
            <KV label="DNS" tip="Where EasyIMS asks this core's BIND for the epc/5gc names, and the IMS domain this core forwards to EasyIMS." value={`${view.dns_address || "host-local"} · forwards ${view.ims_domain || "—"}`} />
          </dl>
        </Card>
      )}

      <Card>
        <CardHeader
          title="Phones on the IMS data network"
          description={
            <>
              Each phone's address on {dnnName}, the one its SIP REGISTER comes from. EasyIMS maps an address to its subscriber with{" "}
              <span className="mono">GET /api/v1/core/ue-lookup?ip=</span>.
            </>
          }
        />
        {ran?.ues_hidden ? (
          <Empty title="Listing phones needs the subscribers.read permission" />
        ) : phones.length === 0 ? (
          <Empty title={`No phone has a session on ${dnnName} now`} />
        ) : (
          <Table>
            <thead>
              <tr>
                <Th>IMSI</Th>
                <Th>Access</Th>
                <Th>Address</Th>
                <Th className="hidden md:table-cell">QoS</Th>
                <Th className="hidden md:table-cell">Since</Th>
              </tr>
            </thead>
            <tbody>
              {phones.map((u) => {
                const s = u.sessions.find((x) => x.dnn.toLowerCase() === dnnName.toLowerCase())!;
                return (
                  <tr key={`${u.rat}/${u.imsi}`}>
                    <Td className="mono text-[12.5px]">
                      <Link to="/subscribers/$imsi" params={{ imsi: u.imsi }} className="hover:text-accent">
                        {u.imsi}
                      </Link>
                    </Td>
                    <Td>
                      <RatBadge rat={u.rat} />
                    </Td>
                    <Td className="mono text-[12.5px]">{[s.ipv4, s.ipv6].filter(Boolean).join(" · ") || "—"}</Td>
                    <Td className="mono hidden text-[12.5px] text-fg-muted md:table-cell">
                      {u.rat === "5g" ? "5QI" : "QCI"} {s.qos || "—"}
                    </Td>
                    <Td className="hidden text-[12.5px] text-fg-muted md:table-cell">{u.since ? fmtRelative(u.since) : "—"}</Td>
                  </tr>
                );
              })}
            </tbody>
          </Table>
        )}
      </Card>
    </div>
  );
}

function KV({ label, value, tip }: { label: string; value: React.ReactNode; tip: string }) {
  return (
    <div className="flex flex-col gap-1 px-4 py-2 sm:flex-row sm:items-center sm:justify-between">
      <Tip content={tip}>
        <dt className="cursor-default text-fg-muted">{label}</dt>
      </Tip>
      <dd className="mono min-w-0 break-all text-[12.5px] sm:text-right">{value}</dd>
    </div>
  );
}

const stateIcon: Record<CheckState, { icon: React.ReactNode; tone: string }> = {
  met: { icon: <CheckCircle2 className="size-4" />, tone: "text-ok" },
  action: { icon: <XCircle className="size-4" />, tone: "text-err" },
  warn: { icon: <TriangleAlert className="size-4" />, tone: "text-warn" },
  manual: { icon: <CircleDashed className="size-4" />, tone: "text-info" },
  na: { icon: <CircleMinus className="size-4" />, tone: "text-fg-subtle" },
};

function Checklist({ checks, deployed }: { checks: IMSCheck[]; deployed: boolean }) {
  const [open, setOpen] = useState<Set<string>>(new Set());
  const all = open.size === checks.length;
  const md = checklistMarkdown(checks);
  return (
    <Card>
      <CardHeader
        title="EasyIMS core requirements"
        description={`What EasyIMS needs from the packet core, checked against the core ${deployed ? "in force" : "draft (not deployed)"} and its live state. Hand it to whoever runs EasyIMS.`}
        actions={
          <div className="flex gap-2">
            <Button size="sm" variant="outline" onClick={() => setOpen(all ? new Set() : new Set(checks.map((c) => c.key)))}>
              {all ? "Collapse all" : "Expand all"}
            </Button>
            <Button
              size="sm"
              variant="outline"
              onClick={() => void navigator.clipboard?.writeText(md).then(() => toast.success("Copied as Markdown"))}
            >
              <ClipboardCopy className="size-3.5" /> Copy as Markdown
            </Button>
            <Button
              size="sm"
              variant="outline"
              onClick={() => {
                const a = document.createElement("a");
                a.href = URL.createObjectURL(new Blob([md], { type: "text/markdown" }));
                a.download = "easyims-core-requirements.md";
                a.click();
                URL.revokeObjectURL(a.href);
              }}
            >
              <Download className="size-3.5" /> Download
            </Button>
          </div>
        }
      />
      <ol className="divide-y divide-line">
        {checks.map((c, i) => {
          const isOpen = open.has(c.key);
          const si = stateIcon[c.state];
          return (
            <li key={c.key}>
              <button
                type="button"
                className="flex w-full items-center gap-3 px-4 py-2.5 text-left hover:bg-surface-2/60"
                aria-expanded={isOpen}
                onClick={() =>
                  setOpen((cur) => {
                    const n = new Set(cur);
                    if (n.has(c.key)) n.delete(c.key);
                    else n.add(c.key);
                    return n;
                  })
                }
              >
                <span className="text-fg-subtle">{isOpen ? <ChevronDown className="size-4" /> : <ChevronRight className="size-4" />}</span>
                <span className="w-5 text-right text-[12px] text-fg-subtle tabular-nums">{i + 1}</span>
                <span className={cn("shrink-0", si.tone)} aria-label={checkWord(c.state)}>
                  {si.icon}
                </span>
                <span className="min-w-0 flex-1 text-[13px] font-medium">{c.title}</span>
                <Badge tone="neutral" className="hidden sm:inline-flex">
                  {c.neededFor}
                </Badge>
                <span className={cn("w-28 shrink-0 text-right text-[12px]", si.tone)}>{checkWord(c.state)}</span>
              </button>
              {isOpen && (
                <div className="space-y-1.5 bg-surface-2/40 px-4 py-3 pl-[4.25rem] text-[13px]">
                  <p>{c.detail}</p>
                  {c.todo && (
                    <p className="text-fg-muted">
                      <span className="font-medium text-fg">To do: </span>
                      {c.todo}
                    </p>
                  )}
                  {c.link && (
                    <Link to={c.link.to as "/"} className="text-[12.5px] text-accent hover:underline">
                      {c.link.label} →
                    </Link>
                  )}
                </div>
              )}
            </li>
          );
        })}
      </ol>
      <p className="border-t border-line px-4 py-2 text-[12px] text-fg-muted">
        <span className="text-ok">Met</span>: EasyOpen5GS set it and the live state agrees. <span className="text-err">Needs action</span>: change it
        here. <span className="text-warn">Check</span>: set, but the live state disagrees. <span className="text-info">Outside the core</span>: the
        radio, the phones or EasyIMS; not checkable from here.
      </p>
    </Card>
  );
}
