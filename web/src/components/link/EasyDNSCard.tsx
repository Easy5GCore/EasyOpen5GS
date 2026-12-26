// The EasyDNS servers this core owns (GET /easydns), above the EasyDNS link
// card on the DNS page (EasyDNS Servers tab): the setup's progress step by step, each
// node's role (active green, standby blue) and addresses, the pair, this
// core as EasyDNS's source, the verification, and Retry, Switchover and
// Release. Hidden while the core owns no EasyDNS server (Pair with EasyDNS
// starts the owner-code dialog).
import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { Link } from "@tanstack/react-router";
import { toast } from "sonner";
import {
  ArrowLeftRight,
  CheckCircle2,
  Circle,
  CircleX,
  Globe,
  KeyRound,
  Loader2,
  LogOut,
  MinusCircle,
  PauseCircle,
  RefreshCw,
} from "lucide-react";
import { api, ApiError, unwrap } from "@/lib/api";
import { useCan } from "@/lib/auth";
import {
  actions,
  adoptionState,
  checkInfo,
  codeExplain,
  isDelegate,
  nodeTitle,
  roleTone,
  roleWord,
  stepOrder,
  steps as stepText,
  stepState,
  type EasyDNSStatus,
} from "@/lib/easydns";
import { cn, fmtRelative, fmtTime } from "@/lib/utils";
import {
  Badge,
  Button,
  Callout,
  Card,
  CardHeader,
  Confirm,
  ErrorBox,
  Switch,
  Tip,
} from "@/components/ui";
import {
  EasyDNSAdoptDialog,
  useEasyDNS,
  type AdoptMode,
} from "./EasyDNSAdoptDialog";

const stepIcon = (state: string) => {
  switch (state) {
    case "done":
      return <CheckCircle2 className="size-4 text-ok" />;
    case "running":
      return <Loader2 className="size-4 animate-spin text-info" />;
    case "failed":
      return <CircleX className="size-4 text-err" />;
    case "waiting":
      return <PauseCircle className="size-4 text-warn" />;
    case "skipped":
      return <MinusCircle className="size-4 text-fg-subtle" />;
    default:
      return <Circle className="size-4 text-fg-subtle" />;
  }
};

function KV({
  label,
  children,
  tip,
}: {
  label: string;
  children: React.ReactNode;
  tip?: string;
}) {
  const row = (
    <div className="flex min-w-0 gap-1.5 text-[13px]">
      <span className="shrink-0 text-fg-muted">{label}:</span>
      <span className="min-w-0 break-words">{children}</span>
    </div>
  );
  return tip ? <Tip content={tip}>{row}</Tip> : row;
}

const yes = (v: boolean | undefined, good = "Yes", bad = "No") =>
  v === undefined ? (
    <span className="text-fg-muted">Unknown</span>
  ) : (
    <span className={v ? "text-ok" : "text-err"}>{v ? good : bad}</span>
  );

export function EasyDNSCard() {
  const can = useCan();
  const qc = useQueryClient();
  const q = useEasyDNS();
  // EasyManager owns the servers: adopting, retrying, switching over and releasing are its.
  const manage = can("easydns.manage") && !isDelegate(q.data);
  const [dialog, setDialog] = useState<AdoptMode | null>(null);
  const [releasing, setReleasing] = useState(false);
  const [keepSource, setKeepSource] = useState(false);
  const [switching, setSwitching] = useState(false);

  const refresh = () => void qc.invalidateQueries({ queryKey: ["easydns"] });
  const retry = useMutation({
    mutationFn: (release: boolean) =>
      release
        ? unwrap(api.POST("/easydns/release", { body: {} }))
        : unwrap(api.POST("/easydns/retry", { body: {} })),
    onSuccess: (r) => {
      toast.success(`Going on (job ${r.job_id})`);
      refresh();
    },
  });
  const release = useMutation({
    mutationFn: () =>
      unwrap(
        api.POST("/easydns/release", { body: { keep_source: keepSource } }),
      ),
    onSuccess: (r) => {
      toast.success(`Releasing EasyDNS (job ${r.job_id})`);
      setReleasing(false);
      refresh();
    },
  });
  const switchover = useMutation({
    mutationFn: () => unwrap(api.POST("/easydns/switchover")),
    onSuccess: (r) => {
      if (r.accepted)
        toast.success(
          `EasyDNS switches over${r.reason ? `: ${r.reason}` : ""}`,
        );
      else
        toast.error(
          `EasyDNS refused the switchover${r.reason ? `: ${r.reason}` : ""}`,
        );
      setSwitching(false);
      refresh();
    },
  });

  if (q.error) {
    // Not on this core (no service) or not for this user: no card.
    if (
      q.error instanceof ApiError &&
      (q.error.status === 503 || q.error.status === 403)
    )
      return null;
    return <ErrorBox error={q.error} />;
  }
  const st = q.data;
  if (!st || st.state === "none" || st.state === "released") return null;
  const info = adoptionState(st.state);
  const act = actions(st);
  const pair = st.mode === "pair";

  return (
    <div className="space-y-4">
      <Card>
        <CardHeader
          title={
            <span className="flex items-center gap-2">
              <Globe className="size-4" /> EasyDNS Servers
              <Tip content={info.explain}>
                <Badge tone={info.tone}>{info.word}</Badge>
              </Tip>
              {st.pair?.degraded && <Badge tone="err">Degraded</Badge>}
            </span>
          }
          description={`This core owns ${pair ? "the EasyDNS pair" : "EasyDNS"}: it set up ${pair ? "their" : "its"} network${pair ? ", their pair" : ""}, this core as ${pair ? "their" : "its"} source and ${pair ? "their" : "its"} DNS, and keeps reading ${pair ? "their roles" : "its role"}. ${info.explain}`}
          actions={
            manage && (
              <span className="flex flex-wrap items-center gap-1.5">
                {act.confirm && (
                  <Button
                    size="sm"
                    variant="primary"
                    onClick={() => setDialog("confirm")}
                  >
                    <CheckCircle2 className="size-3.5" /> Confirm Addresses
                  </Button>
                )}
                {act.newCode && (
                  <Button
                    size="sm"
                    variant="primary"
                    onClick={() => setDialog("code")}
                  >
                    <KeyRound className="size-3.5" /> New Owner Code
                  </Button>
                )}
                {(act.retry || act.rerun) && (
                  <Button
                    size="sm"
                    variant="outline"
                    loading={retry.isPending}
                    onClick={() => retry.mutate(act.releaseFailed)}
                  >
                    <RefreshCw className="size-3.5" />{" "}
                    {act.rerun
                      ? "Run Again"
                      : act.releaseFailed
                        ? "Retry Release"
                        : "Retry"}
                  </Button>
                )}
                {act.switchover && (
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={() => setSwitching(true)}
                  >
                    <ArrowLeftRight className="size-3.5" /> Switchover
                  </Button>
                )}
                {act.release && (
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() => setReleasing(true)}
                  >
                    <LogOut className="size-3.5" /> Release
                  </Button>
                )}
              </span>
            )
          }
        />
        {(st.last_error && st.state !== "done") || retry.error ? (
          <div className="space-y-3 border-b border-line p-4">
            {st.last_error && st.state !== "done" && (
              <Callout
                tone={st.state === "needs_input" ? "warn" : "err"}
                title={st.last_error.detail}
              >
                {codeExplain(st.last_error.code)}{" "}
                <span className="text-fg-muted">
                  Step:{" "}
                  {stepText[st.last_error.step]?.title ?? st.last_error.step}
                  {st.last_error.node &&
                    `, ${nodeTitle(st.last_error.node, pair)}`}
                  , {fmtRelative(st.last_error.at)}.
                </span>
              </Callout>
            )}
            <ErrorBox error={retry.error} />
          </div>
        ) : null}
        <div className="p-4">
          <Nodes st={st} />
        </div>
      </Card>
      <div className="grid items-start gap-4 lg:grid-cols-2">
        <Steps st={st} />
        <Verification st={st} />
      </div>
      <div className="grid items-start gap-4 lg:grid-cols-2">
        {pair && <PairBox st={st} />}
        <SourceBox st={st} />
      </div>
      {dialog && (
        <EasyDNSAdoptDialog
          open
          onOpenChange={(o) => !o && setDialog(null)}
          mode={dialog}
        />
      )}
      <Confirm
        open={switching}
        onOpenChange={(o) => {
          setSwitching(o);
          if (!o) switchover.reset();
        }}
        title="Switch the EasyDNS pair over?"
        confirmLabel="Switchover"
        loading={switchover.isPending}
        onConfirm={() => switchover.mutate()}
      >
        The active EasyDNS node hands its floating addresses (authoritative and
        recursive) to the standby, which becomes active. Queries in flight
        during the handover may be retried by their clients. EasyDNS decides on
        its own; this core only asks (POST /ha/switchover on EasyDNS).
        <ErrorBox error={switchover.error} className="mt-2" />
      </Confirm>
      <Confirm
        open={releasing}
        onOpenChange={(o) => {
          setReleasing(o);
          if (!o) release.reset();
        }}
        title="Release EasyDNS?"
        confirmLabel="Release"
        danger
        loading={release.isPending}
        onConfirm={() => release.mutate()}
      >
        <p>
          This core gives up ownership of{" "}
          {pair ? "both EasyDNS nodes" : "EasyDNS"}: its owner tokens are
          deleted here and EasyDNS forgets this core as its owner. EasyDNS keeps
          its network, {pair ? "pair, " : ""}zones and settings and runs on its
          own. To own it again, make new owner codes on EasyDNS.
        </p>
        <label className="mt-3 flex items-start gap-2.5">
          <Switch
            checked={keepSource}
            onCheckedChange={setKeepSource}
            label="Keep This Core as a Source"
          />
          <span>
            <span className="text-[13px] font-medium">
              Keep This Core as a Source
            </span>
            <span className="block text-[12px] text-fg-muted">
              On: EasyDNS keeps following this core's DNS manifest (the EasyDNS
              link stays). Off: the link is removed first and EasyDNS keeps the
              last records it had, unfollowed.
            </span>
          </span>
        </label>
        <ErrorBox error={release.error} className="mt-2" />
      </Confirm>
    </div>
  );
}

function Steps({ st }: { st: EasyDNSStatus }) {
  const list = [...st.steps].sort(
    (a, b) => stepOrder.indexOf(a.name) - stepOrder.indexOf(b.name),
  );
  const doneN = list.filter(
    (s) => s.state === "done" || s.state === "skipped",
  ).length;
  return (
    <Card>
      <CardHeader
        title="Setup Steps"
        description="What the setup runs on the EasyDNS servers, in order; Run Again repeats the checks and redeploys only what changed."
        actions={
          <Badge tone={doneN === list.length ? "ok" : "info"}>
            {doneN} of {list.length} Done
          </Badge>
        }
      />
      <div className="p-4">
        {st.running && list.length > 0 && (
          <div
            className="mb-3 h-1.5 overflow-hidden rounded-full bg-surface-2"
            role="progressbar"
            aria-valuenow={doneN}
            aria-valuemin={0}
            aria-valuemax={list.length}
          >
            <div
              className="h-full bg-accent transition-all"
              style={{ width: `${Math.round((doneN / list.length) * 100)}%` }}
            />
          </div>
        )}
        <ol className="space-y-2.5">
          {list.map((s, i) => {
            const t = stepText[s.name];
            const ss = stepState(s.state);
            return (
              <li
                key={s.name}
                className={cn(
                  "flex gap-2.5 text-[13px]",
                  s.state === "pending" && "text-fg-muted",
                )}
              >
                <span className="mt-0.5 shrink-0">{stepIcon(s.state)}</span>
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <Tip content={t?.explain ?? s.name}>
                      <span className="font-medium">
                        {i + 1}. {t?.title ?? s.name}
                      </span>
                    </Tip>
                    <Badge tone={ss.tone}>{ss.word}</Badge>
                    {s.finished && s.state !== "pending" && (
                      <span className="text-[11.5px] text-fg-subtle">
                        {fmtTime(s.finished)}
                      </span>
                    )}
                  </div>
                  {s.detail && (
                    <div className="text-[12px] break-words text-fg-muted">
                      {s.detail}
                    </div>
                  )}
                </div>
              </li>
            );
          })}
        </ol>
        {st.job_id ? (
          <p className="mt-3 text-[12px] text-fg-muted">
            Job:{" "}
            <Link
              to="/jobs/$id"
              params={{ id: String(st.job_id) }}
              className="text-accent hover:underline"
            >
              {st.job_id}
            </Link>
          </p>
        ) : null}
      </div>
    </Card>
  );
}

function Nodes({ st }: { st: EasyDNSStatus }) {
  const pair = st.mode === "pair";
  return (
    <div className={cn("grid gap-3", pair && "md:grid-cols-2")}>
      {st.nodes.map((n) => {
        const active = st.pair?.active === n.node;
        return (
          <div
            key={n.node}
            className="rounded-md border border-line px-3 py-2.5"
          >
            <div className="mb-1.5 flex flex-wrap items-center gap-2 text-[13px]">
              <span className="font-medium">{nodeTitle(n.node, pair)}</span>
              {n.hostname && (
                <span className="mono text-[12px] text-fg-muted">
                  {n.hostname}
                </span>
              )}
              <Tip
                content={
                  pair
                    ? "The node's role in the EasyDNS pair: active holds the floating addresses, standby takes over."
                    : "A single EasyDNS node."
                }
              >
                <Badge tone={roleTone(n.role)}>{roleWord(n.role)}</Badge>
              </Tip>
              {active && pair && (
                <span className="text-[11.5px] text-ok">
                  Holds the Floating Addresses
                </span>
              )}
            </div>
            <div className="space-y-0.5">
              <KV
                label="Management"
                tip="Where the core reaches the node's API (HTTPS), from its owner code."
              >
                <span className="mono">
                  {n.management}:{n.port}
                </span>
              </KV>
              {n.loopback && (
                <KV label="Loopback">
                  <span className="mono">{n.loopback}</span>
                </KV>
              )}
              {n.transit && (
                <KV label="Transit">
                  <span className="mono">{n.transit}</span>
                </KV>
              )}
              {n.link && (
                <KV label="Pair Link">
                  <span className="mono">{n.link}</span>
                </KV>
              )}
              {n.ns_name && (
                <KV label="Name Server">
                  <span className="mono">{n.ns_name}</span>
                </KV>
              )}
              <KV
                label="Answering"
                tip="Whether the node answered the core's last role read (every 15 s)."
              >
                {yes(n.answering)}
                {n.last_heard && (
                  <span className="text-fg-muted">
                    {" "}
                    ({fmtRelative(n.last_heard)})
                  </span>
                )}
              </KV>
              <KV
                label="Claimed"
                tip="The node accepted this core's owner code; its owner token is in this core's secret store."
              >
                {yes(n.claimed)}
                {n.token_prefix && (
                  <span className="mono text-fg-muted">
                    {" "}
                    (Token {n.token_prefix}...)
                  </span>
                )}
              </KV>
              {n.version && <KV label="Version">{n.version}</KV>}
              <KV
                label="Fingerprint"
                tip="sha256 of the node's certificate, pinned from its owner code."
              >
                <span className="mono text-[11.5px] break-all">
                  {n.fingerprint}
                </span>
              </KV>
              {n.detail && (
                <div className="text-[12px] text-err">{n.detail}</div>
              )}
            </div>
          </div>
        );
      })}
      {(st.floating.auth || st.floating.recursive) && (
        <div
          className={cn(
            "space-y-0.5 rounded-md border border-line px-3 py-2.5",
            pair && "md:col-span-2",
          )}
        >
          {st.floating.auth && (
            <KV
              label="Authoritative"
              tip="The floating /32 the authoritative server answers on (the active node holds it)."
            >
              <span className="mono">{st.floating.auth}</span>
            </KV>
          )}
          {st.floating.recursive && (
            <KV
              label="Recursive"
              tip="The floating /32 the recursive resolver answers on: what UEs and NFs use as their DNS server."
            >
              <span className="mono">{st.floating.recursive}</span>
            </KV>
          )}
        </div>
      )}
    </div>
  );
}

function PairBox({ st }: { st: EasyDNSStatus }) {
  const p = st.pair;
  if (!p) return null;
  const failing = p.checks.filter((c) => !c.ok);
  return (
    <Card>
      <CardHeader
        title="EasyDNS Pair"
        description="The two EasyDNS nodes as one pair: which is active and when it last pulsed."
        actions={
          <Badge tone={p.formed && !p.degraded ? "ok" : "err"}>
            {p.degraded ? "Degraded" : p.formed ? "Formed" : "Not Formed"}
          </Badge>
        }
      />
      <div className="space-y-0.5 p-4">
        <KV label="Formed">{yes(p.formed)}</KV>
        <KV label="Active">
          {p.active ? (
            <span className="text-ok">{nodeTitle(p.active, true)}</span>
          ) : (
            <span className="text-err">None</span>
          )}
        </KV>
        {p.last_pulse && (
          <KV label="Last Pulse">{fmtRelative(p.last_pulse)}</KV>
        )}
        {p.version ? <KV label="Deployed Version">{p.version}</KV> : null}
        {p.stage && !p.formed && <KV label="Stage">{p.stage}</KV>}
        {p.retries > 0 && <KV label="Retries">{p.retries}</KV>}
        {p.degraded && (
          <KV label="Degraded">
            <span className="text-err">{p.reason || "Yes"}</span>
          </KV>
        )}
        {p.error && <div className="text-[12px] text-err">{p.error}</div>}
        {failing.map((c) => (
          <div
            key={c.name}
            className={cn("text-[12px]", c.warning ? "text-warn" : "text-err")}
          >
            {c.name}: {c.detail}
          </div>
        ))}
      </div>
    </Card>
  );
}

function SourceBox({ st }: { st: EasyDNSStatus }) {
  const s = st.source;
  if (!s) return null;
  const linked = s.state === "linked";
  return (
    <Card>
      <CardHeader
        title="This Core as Source"
        description="This core as an EasyDNS source: EasyDNS follows its DNS manifest."
        actions={<Badge tone={linked ? "ok" : "err"}>{s.state}</Badge>}
      />
      <div className="space-y-0.5 p-4">
        <KV
          label="State"
          tip="This core as a source on EasyDNS: linked means EasyDNS follows this core's DNS manifest."
        >
          <span className={linked ? "text-ok" : "text-err"}>{s.state}</span>
        </KV>
        <KV
          label="Revision"
          tip="The DNS manifest revision EasyDNS accepted, and the core's current one."
        >
          <span
            className={
              s.accepted_revision === s.revision ? "text-ok" : "text-warn"
            }
          >
            {s.accepted_revision} of {s.revision}
          </span>
        </KV>
        <KV label="Zones">{s.zones}</KV>
        <KV label="Records">{s.records}</KV>
        {s.conflicts > 0 && (
          <KV label="Conflicts">
            <span className="text-err">{s.conflicts}</span>
          </KV>
        )}
        {s.held && (
          <KV label="Held">
            <span className="text-warn">{s.held_reason || "Yes"}</span>
          </KV>
        )}
        {s.ha && <KV label="Core Pair Seen">{yes(true)}</KV>}
        {s.last_error && (
          <div className="text-[12px] text-err">{s.last_error}</div>
        )}
      </div>
    </Card>
  );
}

function Verification({ st }: { st: EasyDNSStatus }) {
  const v = st.verify;
  if (!v.checks?.length) return null;
  return (
    <Card>
      <CardHeader
        title="Verification"
        description="The checks after the last run: the source follows the current revision, every zone loads, the pair agrees and each name server answers."
        actions={
          <>
            <Badge tone={v.ok ? "ok" : "err"}>
              {v.ok ? "Passed" : "Failed"}
            </Badge>
            {v.at && (
              <span className="text-[12px] text-fg-muted">
                {fmtRelative(v.at)}
              </span>
            )}
          </>
        }
      />
      <ul className="divide-y divide-line">
        {v.checks.map((c) => {
          const ci = checkInfo(c.name);
          return (
            <li key={c.name} className="flex gap-2.5 px-4 py-2.5 text-[13px]">
              <span className="mt-0.5 shrink-0">
                {c.ok ? (
                  <CheckCircle2 className="size-4 text-ok" />
                ) : (
                  <CircleX className="size-4 text-err" />
                )}
              </span>
              <div className="min-w-0 flex-1">
                <div className="flex flex-wrap items-center gap-2">
                  <Tip content={ci.explain || c.name}>
                    <span className="font-medium">{ci.title}</span>
                  </Tip>
                  <Badge tone={c.ok ? "ok" : "err"}>
                    {c.ok ? "Passed" : "Failed"}
                  </Badge>
                </div>
                {c.detail && (
                  <div className="text-[12px] break-words text-fg-muted">
                    {c.detail}
                  </div>
                )}
              </div>
            </li>
          );
        })}
      </ul>
    </Card>
  );
}
