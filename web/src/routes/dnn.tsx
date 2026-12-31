// Data networks: the DNNs (APNs in 4G) of the core in force with their UE
// pools, return path (NAT or BGP), DNS and MTU, and the sessions on each now
// (SMF info API); Settings edits them in the core draft, as Core setup's
// data network step, then Review and Deploy.
import { useState } from "react";
import { Link, useNavigate } from "@tanstack/react-router";
import { toast } from "sonner";
import { Globe, Play, Save, Undo2 } from "lucide-react";
import { api, unwrap, type CoreDNN as DNN } from "@/lib/api";
import { useLiveQuery } from "@/lib/live";
import { cidrIP, firstHost } from "@/lib/core";
import { dnnLive, poolSize, sourcesDown } from "@/lib/ran";
import { fmtRelative } from "@/lib/utils";
import { Page } from "@/components/layout/AppShell";
import { SectionLayout } from "@/components/layout/SectionLayout";
import { useSectionTab } from "@/components/layout/useSectionTab";
import { pageSections } from "@/lib/sections";
import { Badge, Button, Callout, Card, CardHeader, Confirm, Dot, Empty, ErrorBox, PageActionBar, PageHeader, Spinner, Table, Td, Th, Tip } from "@/components/ui";
import { Meter } from "@/components/overview/parts";
import { HistoryButton } from "@/components/history/SettingsHistory";
import { DnnStep } from "@/components/core/steps";
import { DeployStep, draftProblemsTitle, ProblemList, ReviewStep } from "@/components/core/CoreDeploy";
import { useCoreDraft } from "@/components/core/useCoreDraft";
import { useRAN } from "@/components/ran/parts";

type Tab = "networks" | "settings" | "review" | "deploy";

export function DataNetworksPage() {
  const navigate = useNavigate();
  const c = useCoreDraft();
  const ran = useRAN();
  const status = useLiveQuery({ topic: "status:core", queryKey: ["core-status"], queryFn: () => unwrap(api.GET("/core/status")) });
  const dnnSections = pageSections<Tab>("/dnn", { hidden: [...(c.writable ? [] : ["review"]), ...(c.jobId ? [] : ["deploy"])] });
  const [tab, setTab] = useSectionTab<Tab>("/dnn", dnnSections, "networks", ["review", "deploy"]);
  const [toReview, setToReview] = useState(false);

  if (!c.work || !c.st.data) {
    return (
      <Page>
        <ErrorBox error={c.st.error} />
        {!c.st.error && <Spinner />}
      </Page>
    );
  }
  const state = c.st.data;
  const applied = state.applied ?? undefined;
  const problems = state.problems ?? [];
  const review = async () => {
    setToReview(true);
    const ok = await c.saveNow();
    setToReview(false);
    if (ok) setTab("review");
  };
  const navItems = dnnSections;
  const onSelect = (t: Tab) => (t === "review" ? void review() : setTab(t));
  const goStep = (s: string) => (s === "dnns" ? setTab("settings") : void navigate({ to: "/core" }));

  return (
    <SectionLayout id="dnn" title="Data Networks" sections={navItems} current={tab} onSelect={onSelect}>
    <Page>
      <PageHeader
        icon={<Globe className="size-4.5" />}
        title="Data networks"
        description="The data networks phones ask for (DNN in 5G, APN in 4G): each hands out addresses from its UE pool and needs a way back for replies, NAT to the internet or a route announced over BGP. Changes go to the core draft; nothing is live until you deploy."
        actions={<HistoryButton kind="core" />}
      />
      <ErrorBox error={c.save.error} className="mb-4" />
      {problems.length > 0 && tab !== "review" && tab !== "deploy" && (
        <Callout
          tone={problems.some((p) => p.severity === "error") ? "warn" : "info"}
          title={draftProblemsTitle(problems)}
          className="mb-4"
        >
          <ProblemList problems={problems} goStep={goStep} />
        </Callout>
      )}

      {tab === "networks" &&
        (applied ? (
          <Networks
            dnns={applied.dnns}
            draft={c.work.dnns}
            bgp={!!applied.bgp?.neighbors?.length || !!(applied.ims?.enabled && applied.ims.bgp)}
            bgpUp={(status.data?.bgp.neighbors ?? []).filter((n) => n.state === "Established").length}
            ran={ran.data}
            ranError={ran.error}
          />
        ) : (
          <Card>
            <Empty icon={<Globe className="size-6" />} title="The core is not deployed">
              The draft's data networks are under Settings; deploy them from here or from{" "}
              <Link to="/core" className="text-accent hover:underline">
                Core setup
              </Link>
              .
            </Empty>
          </Card>
        ))}
      {tab === "settings" && (
        <fieldset disabled={!c.writable} className="min-w-0">
          <DnnStep site={c.work} set={c.set} problems={problems} facts={c.facts} writable={c.writable} />
        </fieldset>
      )}
      {tab === "review" && (
        <ReviewStep
          canDeploy={c.writable && c.missing.length === 0}
          deploying={c.deploy.isPending}
          onDeploy={(ack, overwrite) => c.deploy.mutate({ ack, overwrite }, { onSuccess: () => setTab("deploy") })}
          error={c.deploy.error}
          goStep={goStep}
          deployed={state.deployed}
        />
      )}
      {tab === "deploy" && <DeployStep jobId={c.jobId} onBack={() => void review()} />}

      <PageActionBar>
        {state.deployed ? <Badge tone="ok">deployed</Badge> : <Badge>not deployed</Badge>}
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
        Your data network changes are not saved and will be lost.
      </Confirm>
    </Page>
    </SectionLayout>
  );
}

const same = (a: DNN | undefined, b: DNN | undefined) => JSON.stringify(a ?? null) === JSON.stringify(b ?? null);

function Networks({
  dnns,
  draft,
  bgp,
  bgpUp,
  ran,
  ranError,
}: {
  dnns: DNN[];
  draft: DNN[];
  bgp: boolean;
  bgpUp: number;
  ran?: import("@/lib/ran").RANState;
  ranError: unknown;
}) {
  const down = sourcesDown(ran).filter((s) => s.startsWith("SMF"));
  const changed = draft.length !== dnns.length || dnns.some((d) => !same(d, draft.find((x) => x.name === d.name)));
  // The SMF hands every phone one MTU, the smallest (core/render.go).
  const mtu = dnns.reduce((m, d) => (d.mtu && (!m || d.mtu < m) ? d.mtu : m), 0);
  return (
    <div className="space-y-4">
      {changed && (
        <Callout tone="info" title="The draft differs from what runs">
          The table shows the data networks in force. Your draft changes them: Review & deploy to apply.
        </Callout>
      )}
      <Card>
        <CardHeader
          title="Data networks in force"
          description={
            <>
              Sessions are read from the SMF every 5 seconds{ran ? `, updated ${fmtRelative(ran.checked_at)}` : ""}. The SMF hands out the addresses;
              the UPF routes the pool and answers as its gateway.
            </>
          }
        />
        <ErrorBox error={ranError} className="m-4" />
        {down.length > 0 && <p className="border-b border-line px-4 py-2 text-[12px] text-warn">Sessions unknown: {down.join("; ")}.</p>}
        <Table>
          <thead>
            <tr>
              <Th>Name</Th>
              <Th>UE pool</Th>
              <Th>Sessions now</Th>
              <Th>Return path</Th>
              <Th className="hidden lg:table-cell">DNS</Th>
              <Th className="hidden md:table-cell text-right">MTU</Th>
            </tr>
          </thead>
          <tbody>
            {dnns.map((d) => {
              const live = dnnLive(ran?.dnns, d.name);
              const size = poolSize(d.subnet);
              const used = live?.ipv4 ?? 0;
              const ims = d.purpose === "ims" || d.name.toLowerCase() === "ims";
              const ut = d.purpose === "ut" || d.name.toLowerCase() === "xcap";
              const wifi = d.purpose === "wifi" || d.name.toLowerCase() === "wifi";
              return (
                <tr key={d.name}>
                  <Td>
                    <span className="mono font-medium">{d.name}</span>
                    <div className="mt-0.5 flex gap-1">
                      {ims && (
                        <Tip content="IMS signalling: SIP and voice to EasyIMS. New subscriber sessions on it default to QCI/5QI 5, ARP 1; the SMF hands out the P-CSCF addresses.">
                          <span className="cursor-default">
                            <Badge tone="info">IMS</Badge>
                          </span>
                        </Tip>
                      )}
                      {wifi && (
                        <Tip content="Trusted Wi-Fi (Hotspot 2.0): the TWAG's pool over S2a. NATed like internet, never in OSPF and not announced over BGP; the gateway (.1) is the TWAG's virtual gateway, so the first phone gets .2.">
                          <span className="cursor-default">
                            <Badge tone="info">Wi-Fi / TWAG</Badge>
                          </span>
                        </Tip>
                      )}
                      {ut && (
                        <Tip content="Ut: XCAP to EasyIMS for supplementary services (call forwarding, barring). iPhones open it next to ims.">
                          <span className="cursor-default">
                            <Badge tone="info">Ut / XCAP</Badge>
                          </span>
                        </Tip>
                      )}
                      {!same(d, draft.find((x) => x.name === d.name)) && <Badge tone="warn">changed in draft</Badge>}
                    </div>
                  </Td>
                  <Td className="mono text-[12.5px]">
                    {d.subnet}
                    <p className="text-[11.5px] text-fg-subtle">gateway {d.gateway || firstHost(d.subnet) || cidrIP(d.subnet)}</p>
                  </Td>
                  <Td className="min-w-44">
                    {ran && down.length === 0 ? (
                      <Tip
                        content={`PDN connections (4G) and PDU sessions (5G) on ${d.name} the SMF holds now, and how many of the pool's ${size.toLocaleString()} addresses they use (network, gateway and broadcast excluded).`}
                      >
                        <div className="cursor-default">
                          <p className="text-[13px] tabular-nums">
                            <span className="font-medium">{(live?.sessions ?? 0).toLocaleString()}</span>
                            <span className="text-fg-muted">
                              {" "}
                              · 4G {live?.sessions_4g ?? 0} · 5G {live?.sessions_5g ?? 0}
                            </span>
                          </p>
                          {size > 0 && (
                            <div className="mt-1 flex items-center gap-2">
                              <div className="w-24">
                                <Meter value={used} max={size} />
                              </div>
                              <span className="text-[11.5px] text-fg-subtle tabular-nums">
                                {used.toLocaleString()} / {size.toLocaleString()}
                              </span>
                            </div>
                          )}
                        </div>
                      </Tip>
                    ) : (
                      <span className="text-fg-subtle">—</span>
                    )}
                  </Td>
                  <Td>
                    <ReturnPath d={d} bgp={bgp} bgpUp={bgpUp} />
                  </Td>
                  <Td className="mono hidden text-[12.5px] text-fg-muted lg:table-cell">
                    {(d.dns ?? []).join(", ") || "—"}
                    {(d.pcscf ?? []).length > 0 && <p className="text-[11.5px]">P-CSCF {(d.pcscf ?? []).join(", ")}</p>}
                  </Td>
                  <Td className="mono hidden text-right text-[12.5px] text-fg-muted md:table-cell">
                    {d.mtu && mtu && d.mtu !== mtu ? (
                      <Tip content={`Open5GS's SMF hands every phone one MTU: the smallest of the data networks', ${mtu}. This network's ${d.mtu} is not used.`}>
                        <span className="cursor-default">
                          {mtu} <s className="text-fg-subtle">{d.mtu}</s>
                        </span>
                      </Tip>
                    ) : (
                      d.mtu || "—"
                    )}
                  </Td>
                </tr>
              );
            })}
          </tbody>
        </Table>
        <p className="border-t border-line px-4 py-2 text-[12px] text-fg-muted">
          UE pools are announced over BGP only, never into OSPF: the routers next to this core may reuse those subnets. NAT rewrites the phones'
          addresses to the egress interface's, so the far end can't reach them; IMS pools must be announced instead.
        </p>
      </Card>
    </div>
  );
}

function ReturnPath({ d, bgp, bgpUp }: { d: DNN; bgp: boolean; bgpUp: number }) {
  const items: React.ReactNode[] = [];
  if (d.nat) {
    items.push(
      <Tip key="nat" content="Traffic from the pool leaves through the NAT interface with that interface's address (masquerade): replies come back to it. Good for the internet; the far end can't open connections to phones.">
        <span className="cursor-default">
          <Badge tone="neutral">NAT</Badge>
        </span>
      </Tip>,
    );
  }
  if (d.announce) {
    items.push(
      <Tip
        key="bgp"
        content={
          bgp
            ? `The pool is announced to the BGP neighbours (EasyIMS or the provider edge): they route replies to this core, addresses unchanged. ${bgpUp} neighbour${bgpUp === 1 ? "" : "s"} established now.`
            : "Marked to be announced over BGP, but the core has no BGP neighbour: set one under Network → Dynamic routing or IMS & voice."
        }
      >
        <span className="cursor-default">
          <Badge tone={bgp ? (bgpUp > 0 ? "ok" : "warn") : "warn"}>BGP{bgp ? (bgpUp > 0 ? " · up" : " · down") : " · no neighbour"}</Badge>
        </span>
      </Tip>,
    );
  }
  if (items.length === 0) {
    return (
      <Tip content="Neither NAT nor a BGP announcement: replies reach the pool only if the routers next to this core have a static route to it through this host.">
        <span className="cursor-default">
          <Badge tone="warn">routed · static route needed</Badge>
        </span>
      </Tip>
    );
  }
  return <div className="flex flex-wrap gap-1">{items}</div>;
}
