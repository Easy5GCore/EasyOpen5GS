// The EasyIMS link on the IMS & voice page: link status, the pair dialog,
// the linked badge and pending approvals (GET /link, /link/changes/*). The
// EasyDNS link and servers are on the DNS page (routes/dns.tsx): one line
// below points there.
//
// OWNER: L4. The IMS & voice page (routes/ims.tsx) renders <IMSLinkPanel />
// at the top of its Status tab and <IMSLinkBadge /> in its page header.
// Keep the exported names and props so the page needs no change.
import { useEffect, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import {
  ExternalLink,
  Hand,
  Link2,
  ListChecks,
  Play,
  RefreshCw,
  Settings2,
  Unlink,
  Undo2,
} from "lucide-react";
import { api, unwrap } from "@/lib/api";
import { useCan } from "@/lib/auth";
import {
  allChecks,
  autoApplyOptions,
  changeKinds,
  checkTally,
  heartbeatAge,
  linkStateInfo,
  peerChecks,
  pendingApprovals,
  remaining,
  scopeTitle,
} from "@/lib/link";
import { fmtDuration, fmtRelative, fmtTime } from "@/lib/utils";
import {
  Badge,
  Button,
  Callout,
  Card,
  CardHeader,
  Confirm,
  ErrorBox,
  Table,
  Td,
  Th,
  Tip,
} from "@/components/ui";
import { Cell, N, Split, SplitCard } from "@/components/overview/parts";
import { ChangeDialog } from "@/components/link/ChangeDialog";
import { DNSPointer } from "@/components/dns/DNSPointer";
import { LinkSettingsDialog } from "@/components/link/LinkSettingsDialog";
import { PairDialog } from "@/components/link/PairDialog";
import { UnlinkDialog } from "@/components/link/UnlinkDialog";
import {
  ChangeStatusBadge,
  CheckRows,
  ImpactBadge,
  StateBadge,
  useLink,
} from "@/components/link/parts";

export interface IMSLinkPanelProps {
  /** The IMS settings' managed_by in force: "", "local" or "link:<id>". */
  managedBy?: string;
  /** Opens the Settings tab (e.g. after unlinking, to edit by hand). */
  onSettings?: () => void;
}

function useNow(active: boolean, ms = 1000) {
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    if (!active) return;
    const t = setInterval(() => setNow(Date.now()), ms);
    return () => clearInterval(t);
  }, [active, ms]);
  return now;
}

/** Link status, pairing and approvals: a card above "Core status for IMS". */
export function IMSLinkPanel({ managedBy, onSettings }: IMSLinkPanelProps) {
  const can = useCan();
  const manage = can("link.manage");
  const qc = useQueryClient();
  const q = useLink();
  const v = q.data;
  const [pairing, setPairing] = useState(false);
  const [unlinking, setUnlinking] = useState(false);
  const [settings, setSettings] = useState(false);
  const [overrideAsk, setOverrideAsk] = useState<boolean | null>(null);
  const [changeID, setChangeID] = useState<string | null>(null);
  const [showAll, setShowAll] = useState(false);
  const now = useNow(v?.state === "pairing");

  const revoke = useMutation({
    mutationFn: () =>
      unwrap(
        api.DELETE("/link/pairing-codes", {
          params: { query: { kind: "easyims" } },
        }),
      ),
    onSuccess: (r) => {
      toast.success(
        r.revoked
          ? "The pairing link no longer works"
          : "No pairing link was open",
      );
      void qc.invalidateQueries({ queryKey: ["link"] });
    },
  });
  const override = useMutation({
    mutationFn: (on: boolean) =>
      unwrap(api.PUT("/link/settings", { body: { override: on } })),
    onSuccess: (_r, on) => {
      toast.success(
        on
          ? "The IMS settings are yours now; EasyIMS's changes are refused until you give them back"
          : "Given back to EasyIMS: its next sync plans its settings again",
      );
      setOverrideAsk(null);
      void qc.invalidateQueries({ queryKey: ["link"] });
      void qc.invalidateQueries({ queryKey: ["core-site"] });
      void qc.invalidateQueries({ queryKey: ["core-ims"] });
    },
  });
  const runChecks = useMutation({
    mutationFn: () => unwrap(api.POST("/link/checks/run")),
    onSuccess: () => {
      toast.success("Checks run");
      void qc.invalidateQueries({ queryKey: ["link"] });
    },
  });

  if (q.error) return <ErrorBox error={q.error} className="mb-4" />;
  if (!v) return null;

  const state = v.state;
  const info = linkStateInfo(state);
  const linked = state !== "unlinked" && state !== "pairing";
  const dialogs = (
    <>
      <PairDialog open={pairing} onOpenChange={setPairing} />
      {linked && v.peer && (
        <UnlinkDialog
          open={unlinking}
          onOpenChange={setUnlinking}
          peer={v.peer.name}
        />
      )}
      {linked && settings && (
        <LinkSettingsDialog
          open={settings}
          onOpenChange={setSettings}
          view={v}
        />
      )}
      <ChangeDialog
        id={changeID}
        onOpenChange={(o) => !o && setChangeID(null)}
        canManage={manage}
      />
      <Confirm
        open={overrideAsk !== null}
        onOpenChange={(o) => !o && setOverrideAsk(null)}
        title={
          overrideAsk
            ? "Take the IMS settings over locally?"
            : "Give the IMS settings back to EasyIMS?"
        }
        confirmLabel={overrideAsk ? "Take over" : "Give back"}
        danger={!!overrideAsk}
        loading={override.isPending}
        onConfirm={() => override.mutate(!!overrideAsk)}
      >
        {overrideAsk ? (
          <>
            For an emergency on the core: the Settings tab unlocks and you edit
            and deploy the IMS settings yourself. The link stays paired but
            paused: EasyIMS's changes get link.overridden and EasyIMS shows
            "managed on the core". Nothing is deployed now.
          </>
        ) : (
          <>
            EasyIMS manages the IMS settings again. Its next sync sends its
            settings as a plan; anything you changed by hand that differs from
            it is replaced when that plan is applied (disruptive steps still
            need a person).
          </>
        )}
        <ErrorBox error={override.error} className="mt-2" />
      </Confirm>
    </>
  );

  // ------------------------------------------------------------ not linked
  if (!linked) {
    const left = remaining(v.pairing_expires_at, now);
    const byHand = !managedBy || managedBy === "local";
    return (
      <>
        <div className="mb-4 space-y-4">
          <Card>
            <CardHeader
              title={
                <span className="flex items-center gap-2">
                  EasyIMS link <StateBadge state={state} />
                </span>
              }
              description="Pair this core with EasyIMS and EasyIMS keeps the IMS settings here in step with its own: the P-CSCF, Rx, N5, BGP, DNS and the ims and xcap data networks. You stay in control of everything else on this core."
              actions={
                manage &&
                (state === "pairing" ? (
                  <>
                    <Button
                      size="sm"
                      variant="ghost"
                      onClick={() => revoke.mutate()}
                      loading={revoke.isPending}
                    >
                      Revoke pairing link
                    </Button>
                    <Button
                      size="sm"
                      variant="outline"
                      onClick={() => setPairing(true)}
                    >
                      <Link2 className="size-3.5" /> New pairing link
                    </Button>
                  </>
                ) : (
                  <Button
                    size="sm"
                    variant="primary"
                    onClick={() => setPairing(true)}
                  >
                    <Link2 className="size-3.5" /> Pair with EasyIMS
                  </Button>
                ))
              }
            />
            <div className="space-y-3 p-4">
              {state === "pairing" && (
                <Callout
                  tone="info"
                  title={
                    left.expired
                      ? "The pairing link expired"
                      : `Waiting for EasyIMS: the pairing link works for ${left.text} more`
                  }
                >
                  Paste the link on EasyIMS's Packet core page. The link was
                  shown once when you made it; if you no longer have it, revoke
                  it and make a new one. Expires {fmtTime(v.pairing_expires_at)}
                  .
                </Callout>
              )}
              <ol className="grid gap-2 text-[13px] md:grid-cols-3">
                {[
                  [
                    "Make a pairing link here",
                    "Choose what EasyIMS may do (read subscribers, copy SIM keys, restart the MME and AMF) and what it may apply without a person. The link holds a one-time code and this core's certificate pin.",
                  ],
                  [
                    "Paste it on EasyIMS",
                    "EasyIMS checks the pin, so it talks to this core and no other, then pairs and sends its IMS settings. Its token works only from its own address.",
                  ],
                  [
                    "Review, then apply",
                    "EasyIMS shows the plan with its impact (hitless, brief or disruptive). Nothing changes here until it is applied; with Ask me first, it also waits for you on this page.",
                  ],
                ].map(([t, d], i) => (
                  <li
                    key={t}
                    className="flex gap-2.5 rounded-md border border-line px-3 py-2.5"
                  >
                    <span className="flex size-5 shrink-0 items-center justify-center rounded-full bg-accent-soft text-[11px] font-semibold text-accent">
                      {i + 1}
                    </span>
                    <span>
                      <span className="font-medium">{t}</span>
                      <span className="block text-[12px] text-fg-muted">
                        {d}
                      </span>
                    </span>
                  </li>
                ))}
              </ol>
              <p className="text-[12.5px] text-fg-muted">
                {byHand ? (
                  <>
                    Until then the IMS settings are yours: set them by hand on
                    the{" "}
                    <button
                      type="button"
                      className="text-accent hover:underline"
                      onClick={onSettings}
                    >
                      Settings tab
                    </button>
                    . If you detached from EasyIMS earlier, the settings it had
                    made stay in force there.
                  </>
                ) : (
                  info.explain
                )}
              </p>
              <ErrorBox error={revoke.error} />
            </div>
          </Card>
          <DNSPointer />
        </div>
        {dialogs}
      </>
    );
  }

  // ------------------------------------------------------------ linked
  const peer = v.peer;
  const st = v.status;
  const hb = heartbeatAge(
    v.last_heartbeat?.sent_at ?? st?.last_heartbeat_at,
    Date.now(),
  );
  const checks = allChecks(st?.checks, peerChecks(v.last_heartbeat?.status));
  const tally = checkTally(checks);
  const shown = showAll
    ? checks
    : checks.filter((c) => c.result === "fail" || c.result === "warn");
  const pend = pendingApprovals(v.changes);
  const pol = autoApplyOptions.find((o) => o.value === v.policy.auto_apply);
  const inSync =
    st?.intent_revision != null &&
    st.intent_revision === st.intent_applied_revision;

  // The dialogs sit at the same place in both branches, so a dialog stays
  // open (with its state) when the link changes state under it.
  return (
    <>
      <div className="mb-4 space-y-4">
        {pend.length > 0 && (
          <Callout
            tone="warn"
            title={`${pend.length} change${pend.length > 1 ? "s" : ""} from EasyIMS wait${pend.length > 1 ? "" : "s"} for you`}
          >
            <ul className="mt-1 space-y-1.5">
              {pend.map((c) => (
                <li key={c.id} className="flex flex-wrap items-center gap-2">
                  <ImpactBadge impact={c.impact} />
                  <span>{changeKinds[c.kind]}</span>
                  <span className="text-fg-muted">
                    · intent revision {c.intent_revision} ·{" "}
                    {fmtRelative(c.created_at)}
                  </span>
                  <Button
                    size="sm"
                    variant={manage ? "primary" : "outline"}
                    onClick={() => setChangeID(c.id)}
                  >
                    {manage ? "Review and approve" : "View"}
                  </Button>
                </li>
              ))}
            </ul>
          </Callout>
        )}
        {state === "overridden" && (
          <Callout
            tone="warn"
            title={`Taken over locally${v.overridden_by ? ` by ${v.overridden_by}` : ""}${v.overridden_at ? ` ${fmtRelative(v.overridden_at)}` : ""}`}
          >
            {info.explain}{" "}
            {manage && (
              <button
                type="button"
                className="text-accent hover:underline"
                onClick={() => setOverrideAsk(false)}
              >
                Give back to EasyIMS
              </button>
            )}
          </Callout>
        )}
        {state === "unreachable" && (
          <Callout
            tone="warn"
            title={`EasyIMS not heard from ${hb ? `for ${fmtDuration(hb.seconds)}` : "since pairing"}`}
          >
            {info.explain}
          </Callout>
        )}
        {st?.drift && (
          <Callout tone="warn" title="The core no longer matches the link">
            {st.drift.detail}
            {st.drift.paths?.length ? (
              <span className="mono"> ({st.drift.paths.join(", ")})</span>
            ) : null}
            . A rollback in History or a hand edit did this. EasyIMS sees it on
            its next heartbeat and offers Re-apply (a new plan for you or
            EasyIMS to apply) or Accept (it adopts the core's values).
          </Callout>
        )}

        <SplitCard
          icon={<Link2 />}
          title="EasyIMS link"
          badge={
            <span className="flex items-center gap-1.5">
              <StateBadge state={state} />
              <Tip content="While linked, EasyIMS owns the IMS settings (site.ims): they are read-only here and on Core setup. Take them over locally for an emergency.">
                <Badge tone="accent">
                  {state === "overridden"
                    ? "managed here"
                    : "managed by EasyIMS"}
                </Badge>
              </Tip>
            </span>
          }
          link={
            <span className="flex items-center gap-1.5">
              {manage && (
                <>
                  <Button
                    size="sm"
                    variant="ghost"
                    onClick={() => setSettings(true)}
                  >
                    <Settings2 className="size-3.5" /> Link settings
                  </Button>
                  {state !== "overridden" ? (
                    <Tip content="Emergency on the core: unlock the IMS settings here and pause EasyIMS's changes">
                      <Button
                        size="sm"
                        variant="ghost"
                        onClick={() => setOverrideAsk(true)}
                      >
                        <Hand className="size-3.5" /> Take over locally
                      </Button>
                    </Tip>
                  ) : (
                    <Button
                      size="sm"
                      variant="ghost"
                      onClick={() => setOverrideAsk(false)}
                    >
                      <Undo2 className="size-3.5" /> Give back
                    </Button>
                  )}
                  <Button
                    size="sm"
                    variant="outline"
                    onClick={() => setUnlinking(true)}
                  >
                    <Unlink className="size-3.5" /> Unlink
                  </Button>
                </>
              )}
            </span>
          }
        >
          <Split className="grid-cols-2 lg:grid-cols-3 xl:grid-cols-6">
            <Cell
              label="EasyIMS"
              value={<span className="text-[17px]">{peer?.name ?? "—"}</span>}
              sub={
                <>
                  {peer?.version ? `version ${peer.version}` : "version —"} ·
                  link API v{(peer?.link_api ?? []).join(", v") || "—"}
                </>
              }
              tip="The paired EasyIMS: its host name (the link's service account is link:<name>), the software version it reports and the link API versions it speaks."
              to={
                peer?.ui_url ? (
                  <a
                    href={peer.ui_url}
                    target="_blank"
                    rel="noreferrer"
                    className="inline-flex items-center gap-1 text-[12px] text-accent hover:underline"
                  >
                    Open EasyIMS <ExternalLink className="size-3" />
                  </a>
                ) : undefined
              }
            />
            <Cell
              label="Last heartbeat"
              value={
                hb
                  ? fmtRelative(
                      v.last_heartbeat?.sent_at ?? st?.last_heartbeat_at,
                    )
                  : "none yet"
              }
              sub={
                hb?.late ? (
                  <N tone="warn">late: expected every 60 s</N>
                ) : (
                  "every 60 s from EasyIMS"
                )
              }
              tip="EasyIMS reports every 60 seconds (± 10) with its status and checks. After 3 minutes without one the link shows not heard from; nothing is undone."
              tone={hb ? (hb.late ? "warn" : "ok") : "warn"}
            />
            <Cell
              label="EasyIMS settings"
              value={
                st?.intent_revision != null
                  ? `rev ${st.intent_revision}`
                  : "none sent"
              }
              sub={
                st?.intent_revision == null
                  ? "EasyIMS hasn't sent its IMS settings"
                  : inSync
                    ? "applied on this core"
                    : `applied: ${st.intent_applied_revision != null ? `rev ${st.intent_applied_revision}` : "none yet"}`
              }
              tip="The revision of the IMS manifest EasyIMS sent (its intent) and the revision applied here. They match when the core is in step with EasyIMS."
              tone={
                st?.intent_revision == null ? "neutral" : inSync ? "ok" : "warn"
              }
            />
            <Cell
              label="Applies on its own"
              value={
                <span className="text-[17px]">
                  {{ none: "nothing", hitless: "hitless", brief: "hitless, brief" }[v.policy.auto_apply] ?? v.policy.auto_apply}
                </span>
              }
              sub={`${v.policy.require_core_approval ? "asks you first" : "no approval here"} · metrics ${v.policy.share_metrics ? "shared" : "not shared"}`}
              tip={`The link's policy. ${pol?.explain ?? ""} Disruptive changes always need a person on EasyIMS${v.policy.require_core_approval ? "; with Ask me first every change also waits for your approval here" : ""}.`}
            />
            <Cell
              label="Grants"
              value={v.scopes.length}
              sub={
                v.scopes
                  .filter((s) => s !== "link.peer")
                  .map(scopeTitle)
                  .join(" · ") || "link API only"
              }
              tip={`What the link token may do: ${v.scopes.join(", ")}. Change it by pairing again.`}
            />
            <Cell
              label="Token works from"
              value={
                <span className="mono text-[15px]">
                  {v.allowed_sources[0] ?? "—"}
                </span>
              }
              sub={
                v.allowed_sources.length > 1
                  ? `and ${v.allowed_sources.length - 1} more`
                  : `paired ${fmtRelative(v.created_at)}`
              }
              tip={`The link token works only from: ${v.allowed_sources.join(", ") || "—"}. Calls from elsewhere get 401 link.source_not_allowed. Widen it under Link settings.`}
            />
          </Split>
        </SplitCard>

        <Card>
          <CardHeader
            title={
              <span className="flex items-center gap-2">
                <ListChecks className="size-4 text-fg-subtle" /> Link checks
              </span>
            }
            description="This core's checks of its side of the link, and EasyIMS's checks of its side from its last heartbeat. Both apps show the same list."
            actions={
              <>
                <Tip content="Passing, needing attention, failing">
                  <span className="flex gap-1">
                    <Badge tone="ok">{tally.pass} pass</Badge>
                    {tally.warn > 0 && (
                      <Badge tone="warn">{tally.warn} warn</Badge>
                    )}
                    {tally.fail > 0 && (
                      <Badge tone="err">{tally.fail} fail</Badge>
                    )}
                  </span>
                </Tip>
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() => setShowAll(!showAll)}
                >
                  {showAll ? "Show problems only" : `Show all ${checks.length}`}
                </Button>
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() => runChecks.mutate()}
                  loading={runChecks.isPending}
                >
                  <RefreshCw className="size-3.5" /> Run now
                </Button>
              </>
            }
          />
          {shown.length ? (
            <CheckRows checks={shown} />
          ) : (
            <p className="px-4 py-3 text-[13px] text-fg-muted">
              {checks.length
                ? "Every check passes."
                : "No checks yet: they run with each heartbeat."}
            </p>
          )}
          <ErrorBox error={runChecks.error} className="m-3" />
        </Card>

        <Card>
          <CardHeader
            title="Link changes"
            description="What EasyIMS applied or asked to apply here, newest first. Each applied change is a core version in History, with one-click rollback."
          />
          {v.changes.length ? (
            <Table>
              <thead>
                <tr>
                  <Th>Change</Th>
                  <Th>Impact</Th>
                  <Th>Status</Th>
                  <Th className="hidden md:table-cell">Revision</Th>
                  <Th>When</Th>
                  <Th />
                </tr>
              </thead>
              <tbody>
                {v.changes.map((c) => (
                  <tr key={c.id} className="hover:bg-surface-2/50">
                    <Td>
                      {changeKinds[c.kind]}
                      <span className="mono block text-[11.5px] text-fg-subtle">
                        {c.id}
                      </span>
                    </Td>
                    <Td>
                      <ImpactBadge impact={c.impact} />
                    </Td>
                    <Td>
                      <ChangeStatusBadge status={c.status} />
                    </Td>
                    <Td className="hidden tabular-nums md:table-cell">
                      {c.intent_revision}
                    </Td>
                    <Td>
                      <Tip content={fmtTime(c.created_at)}>
                        <span>{fmtRelative(c.created_at)}</span>
                      </Tip>
                    </Td>
                    <Td className="text-right">
                      <Button
                        size="sm"
                        variant={
                          c.status === "pending_approval" && manage
                            ? "primary"
                            : "ghost"
                        }
                        onClick={() => setChangeID(c.id)}
                      >
                        {c.status === "pending_approval" && manage ? (
                          <>
                            <Play className="size-3.5" /> Review
                          </>
                        ) : (
                          "Details"
                        )}
                      </Button>
                    </Td>
                  </tr>
                ))}
              </tbody>
            </Table>
          ) : (
            <p className="px-4 py-3 text-[13px] text-fg-muted">
              No changes yet: EasyIMS applies its settings after you review its
              plan there.
            </p>
          )}
        </Card>
        <DNSPointer />
      </div>
      {dialogs}
    </>
  );
}

/** The "linked" badge in the page header, next to History. */
export function IMSLinkBadge({ managedBy }: { managedBy?: string }) {
  const q = useLink();
  const v = q.data;
  if (!v) return null;
  const info = linkStateInfo(v.state);
  if (v.state === "unlinked") {
    return managedBy === "local" ? (
      <Tip content="The IMS settings are managed by hand on this core.">
        <Badge>managed here</Badge>
      </Tip>
    ) : null;
  }
  if (v.state === "pairing") {
    return (
      <Tip content={info.explain}>
        <Badge tone="info">pairing open</Badge>
      </Tip>
    );
  }
  const name = v.peer?.name ?? "EasyIMS";
  return (
    <Tip
      content={`${info.explain} Peer: ${name}${v.peer?.version ? ` (EasyIMS ${v.peer.version})` : ""}.`}
    >
      <Badge tone={v.state === "linked" ? "accent" : "warn"}>
        <Link2 className="size-3" />{" "}
        {v.state === "overridden"
          ? `linked to ${name} · paused`
          : `managed by EasyIMS · ${name}`}
      </Badge>
    </Tip>
  );
}
