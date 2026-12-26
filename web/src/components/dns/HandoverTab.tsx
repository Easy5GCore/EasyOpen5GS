// The Handover tab: EasyDNS becomes the only authoritative DNS of the core's
// names (GET /easydns/handover). What changes on the core (resolver, each
// data network's UE DNS, the SMF's two DNS slots, BIND on the core nodes
// turning into a forward-only cache, the DNS /32 EasyDNS takes over), the
// checks run now (EasyDNS's, and the lookups from both core nodes), the
// steps with their progress and the rollback. Hand Over to EasyDNS asks one
// confirmation; Take DNS Back runs the rollback on request.
import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { ArrowRightLeft, RefreshCw, Undo2 } from "lucide-react";
import { toast } from "sonner";
import { api, unwrap } from "@/lib/api";
import { useCan } from "@/lib/auth";
import { codes, isDelegate, type EasyDNSStatus } from "@/lib/easydns";
import {
  changeText,
  checkLabel,
  dnsMode,
  handoverState,
  handoverStep,
  smfWarning,
  stepState,
  type HandoverPreview,
  type HandoverRec,
} from "@/lib/dnspage";
import { fmtRelative } from "@/lib/utils";
import { Badge, Button, Callout, Card, CardHeader, Confirm, Dot, Empty, ErrorBox, PageActionBar, Spinner, Table, Td, Th, Tip } from "@/components/ui";

type Step = NonNullable<HandoverRec["steps"]>[number];

function Steps({ steps }: { steps: Step[] }) {
  return (
    <ol className="divide-y divide-line">
      {steps.map((s, i) => {
        const w = handoverStep(s.name);
        const st = stepState(s.state);
        return (
          <li key={`${s.name}-${i}`} className="flex items-start gap-3 px-4 py-2.5 text-sm">
            <span className="mt-0.5 w-5 shrink-0 text-right tabular-nums text-fg-subtle">{i + 1}.</span>
            <div className="min-w-0 flex-1">
              <Tip content={w.explain}>
                <span className="font-medium">{w.title}</span>
              </Tip>
              {s.detail && <p className="mt-0.5 break-words text-[12px] text-fg-muted">{s.detail}</p>}
            </div>
            <Tip content={st.explain}>
              <Badge tone={st.tone}>
                <Dot tone={st.tone} /> {st.title}
              </Badge>
            </Tip>
          </li>
        );
      })}
    </ol>
  );
}

function Row({ label, children, mono }: { label: string; children: React.ReactNode; mono?: boolean }) {
  return (
    <tr>
      <Td className="text-fg-muted">{label}</Td>
      <Td className={mono ? "font-mono text-xs leading-5" : undefined}>{children}</Td>
    </tr>
  );
}

function Changes({ pv }: { pv: HandoverPreview }) {
  const p = pv.plan;
  const ns = pv.servers.map((s) => `${s.name} ${s.address}`).join(", ") || "None";
  const warn = smfWarning(p.smf.dropped);
  return (
    <Card>
      <CardHeader
        title="What Changes On The Core"
        description="The core plan in force, deployed again in DNS mode easydns (the draft stays as it is). Each list reads now → after."
      />
      {warn && (
        <Callout tone="warn" title="SMF DNS Slots: Two" className="mx-4 mt-3">
          {warn}
        </Callout>
      )}
      <Table>
        <colgroup>
          <col className="w-56" />
          <col />
        </colgroup>
        <tbody>
          <Row label="Name Servers:" mono>
            {ns}
          </Row>
          <Row label="BIND On The Core:">
            {pv.mode === "easydns" ? "A forward-only cache of " : "Authoritative for the core's zones → a forward-only cache of "}
            {pv.servers.map((s) => s.name).join(" and ") || "the EasyDNS servers"} for its own host (127.0.0.1, no zones), on{" "}
            {pv.named.join(" and ")}
          </Row>
          <Row label="Resolver (Core Zones):" mono>
            {changeText(p.resolver.now, p.resolver.after)}
          </Row>
          {p.ue.map((u) => (
            <Row key={u.dnn} label={`UE DNS: ${u.dnn}`} mono>
              {changeText(u.now, u.after)}
            </Row>
          ))}
          <Row label="SMF DNS List:" mono>
            {changeText(p.smf.now, p.smf.after)}
          </Row>
          <Row label="DNS Address:">
            {pv.adopt ? (
              <>
                <span className="font-mono text-xs">{p.address}/32</span> leaves the core; EasyDNS holds it on its own dummy and announces it into
                OSPF
              </>
            ) : (
              <>None to take over (L2): BIND's interface address ({p.bind || "None"}) stays on the core</>
            )}
          </Row>
        </tbody>
      </Table>
    </Card>
  );
}

function Checks({ pv }: { pv: HandoverPreview }) {
  return (
    <Card>
      <CardHeader title="Checks" description="Run now: EasyDNS's own checks, then the core's names looked up at ns1 and ns2 from this core node and the other one." />
      {pv.checks.length === 0 ? (
        <Empty title="No Checks Run">{pv.mode === "easydns" ? "The handover is done: its steps are below." : "Checks run once the blockers above are cleared."}</Empty>
      ) : (
        <Table>
          <thead>
            <tr>
              <Th className="w-72">Check</Th>
              <Th className="w-28">Result</Th>
              <Th>Detail</Th>
            </tr>
          </thead>
          <tbody>
            {pv.checks.map((c, i) => (
              <tr key={`${c.name}-${i}`}>
                <Td>{checkLabel(c.name)}</Td>
                <Td>
                  <Badge tone={c.ok ? "ok" : "err"}>
                    <Dot tone={c.ok ? "ok" : "err"} /> {c.ok ? "Passed" : "Failed"}
                  </Badge>
                </Td>
                <Td className="break-words text-[12px] text-fg-muted">{c.detail}</Td>
              </tr>
            ))}
          </tbody>
        </Table>
      )}
    </Card>
  );
}

const running = (s?: string) => s === "running" || s === "reverting";

export function HandoverTab({ status }: { status?: EasyDNSStatus }) {
  const can = useCan();
  const qc = useQueryClient();
  // EasyManager owns the servers (the handover changes their network): read-only here.
  const manage = can("easydns.manage") && !isDelegate(status);
  const [confirm, setConfirm] = useState<"" | "apply" | "back">("");
  const q = useQuery({
    queryKey: ["easydns-handover"],
    queryFn: () => unwrap(api.GET("/easydns/handover")),
    enabled: !!status?.adopted,
    staleTime: 30_000,
    retry: false,
    refetchInterval: (x) => (running(x.state.data?.record.state) ? 3_000 : false),
  });
  const done = () => {
    setConfirm("");
    void qc.invalidateQueries({ queryKey: ["easydns-handover"] });
    void qc.invalidateQueries({ queryKey: ["easydns"] });
    void qc.invalidateQueries({ queryKey: ["link-dns"] });
  };
  const apply = useMutation({
    mutationFn: () => unwrap(api.POST("/easydns/handover/apply", { body: { confirm: true } })),
    onSuccess: (r) => {
      toast.success(`Handing over to EasyDNS (job ${r.job_id})`);
      done();
    },
  });
  const back = useMutation({
    mutationFn: () => unwrap(api.POST("/easydns/handover/rollback")),
    onSuccess: (r) => {
      toast.success(`Taking the DNS back to BIND (job ${r.job_id})`);
      done();
    },
  });

  if (!status?.adopted) {
    return (
      <Card>
        <Empty title="No EasyDNS Servers">This core owns none yet: claim them on the EasyDNS Servers tab first.</Empty>
      </Card>
    );
  }
  if (q.isLoading) return <Spinner />;
  const pv = q.data;
  const rec = pv?.record;
  const st = handoverState(rec?.state);
  const rb = rec?.rollback;
  const busy = running(rec?.state);
  const err = rec?.last_error;
  const handedOver = pv?.mode === "easydns" || !!rec?.adopted;
  const warn = smfWarning(pv?.plan.smf.dropped);
  return (
    <div className="space-y-4">
      <ErrorBox error={q.error ?? apply.error ?? back.error} />
      {pv && (
        <>
          <Card>
            <CardHeader
              title={
                <span className="flex items-center gap-2">
                  Handover
                  <Tip content={st.explain}>
                    <Badge tone={st.tone}>
                      <Dot tone={st.tone} /> {st.title}
                    </Badge>
                  </Tip>
                </span>
              }
              description="EasyDNS becomes the only authoritative DNS of the core's names: the phones keep their DNS address (on L3 EasyDNS takes it over as a floating address; on L2 they get EasyDNS's floating recursive address), and the core's BIND becomes a forward-only cache of them for its own host. Any failed step rolls it back in reverse until BIND answers again."
            />
            <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1 px-4 py-3 text-sm">
              <dt className="text-fg-muted">DNS Mode:</dt>
              <dd>
                <Tip content={dnsMode(pv.mode).explain}>
                  <span>{dnsMode(pv.mode).title}</span>
                </Tip>
              </dd>
              {rec?.started_at && (
                <>
                  <dt className="text-fg-muted">Last Run:</dt>
                  <dd>
                    {fmtRelative(rec.started_at)}
                    {rec.by && <span className="text-fg-muted"> By: {rec.by}</span>}
                    {rec.done_at && <span className="text-fg-muted"> Done: {fmtRelative(rec.done_at)}</span>}
                  </dd>
                </>
              )}
              {!!rec?.job_id && (
                <>
                  <dt className="text-fg-muted">Job:</dt>
                  <dd>
                    <Link to="/jobs/$id" params={{ id: String(rec.job_id) }} className="text-accent hover:underline">
                      #{rec.job_id}
                    </Link>
                    {!!rec.deploy_job && (
                      <>
                        <span className="text-fg-muted"> Core Deployment: </span>
                        <Link to="/jobs/$id" params={{ id: String(rec.deploy_job) }} className="text-accent hover:underline">
                          #{rec.deploy_job}
                        </Link>
                      </>
                    )}
                  </dd>
                </>
              )}
              {rec?.adopted && (
                <>
                  <dt className="text-fg-muted">Adopted Address:</dt>
                  <dd className="font-mono text-xs leading-5">
                    {rec.adopted}/32 on {rec.adopt_interface || "EasyDNS"}
                  </dd>
                </>
              )}
            </dl>
            {err && (
              <Callout tone="err" title={`Failed Step: ${handoverStep(err.step).title}`} className="mx-4 mb-3">
                {err.detail}
                {codes[err.code] && <p className="mt-1 text-fg-muted">{codes[err.code]}</p>}
              </Callout>
            )}
          </Card>
          {pv.blockers.length > 0 && !handedOver && (
            <Callout tone="info" title="Hand Over Cannot Run Yet">
              <ul className="list-disc pl-5">
                {pv.blockers.map((b) => (
                  <li key={b}>{b}</li>
                ))}
              </ul>
            </Callout>
          )}
          <Changes pv={pv} />
          <Checks pv={pv} />
          <Card>
            <CardHeader title="Steps" description="What Hand Over runs, in order (the last run's progress when there is one)." />
            <Steps steps={rec?.steps?.length ? rec.steps : pv.steps.map((n) => ({ name: n, state: "pending" }))} />
          </Card>
          {rb && (
            <Card>
              <CardHeader
                title={
                  <span className="flex items-center gap-2">
                    Rollback
                    <Badge tone={rb.ok ? "ok" : busy ? "info" : "err"}>
                      <Dot tone={rb.ok ? "ok" : busy ? "info" : "err"} /> {rb.ok ? "BIND Answers" : busy ? "Running" : "Incomplete"}
                    </Badge>
                  </span>
                }
                description={`Why: ${rb.reason}`}
              />
              <Steps steps={rb.steps} />
            </Card>
          )}
        </>
      )}
      <PageActionBar>
        {!manage && <Badge>Read Only: Needs easydns.manage</Badge>}
        <Button variant="ghost" onClick={() => void q.refetch()} loading={q.isFetching} disabled={busy}>
          <RefreshCw className="size-3.5" /> Run Checks Again
        </Button>
        {handedOver ? (
          <Button variant="danger" disabled={!manage || !pv?.can_back || busy} onClick={() => setConfirm("back")}>
            <Undo2 className="size-3.5" /> Take DNS Back
          </Button>
        ) : (
          <Button variant="primary" disabled={!manage || !pv?.ready || busy} onClick={() => setConfirm("apply")}>
            <ArrowRightLeft className="size-3.5" /> Hand Over to EasyDNS
          </Button>
        )}
      </PageActionBar>
      <Confirm
        open={confirm === "apply"}
        onOpenChange={(v) => !v && setConfirm("")}
        title="Hand Over to EasyDNS"
        confirmLabel="Hand Over"
        loading={apply.isPending}
        onConfirm={() => apply.mutate()}
      >
        <p>The core plan in force is deployed again in DNS mode easydns:</p>
        <ul className="mt-2 list-disc space-y-1 pl-5">
          <li>The UEs get {pv?.servers.map((s) => `${s.name} (${s.address})`).join(" and ")} as DNS servers.</li>
          <li>BIND on {pv?.named.join(" and ")} holds no zone any more: it only forwards its own host's lookups to them.</li>
          {pv?.adopt && <li>EasyDNS takes over {pv.plan.address}/32 and announces it into OSPF.</li>}
          {warn && <li className="text-warn">{warn}</li>}
        </ul>
        <p className="mt-2 text-fg-muted">Phones keep their DNS address, so no function restarts and no session drops. Any failed step rolls it all back.</p>
      </Confirm>
      <Confirm
        open={confirm === "back"}
        onOpenChange={(v) => !v && setConfirm("")}
        title="Take DNS Back"
        confirmLabel="Take DNS Back"
        danger
        loading={back.isPending}
        onConfirm={() => back.mutate()}
      >
        EasyDNS drops the core's DNS address, the core plan is deployed again in DNS mode local (BIND holds the zones again, the address comes back
        on the core), and BIND must answer. EasyDNS keeps serving the core's zones.
      </Confirm>
    </div>
  );
}
