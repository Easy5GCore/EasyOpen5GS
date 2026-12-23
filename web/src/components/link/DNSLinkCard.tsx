// The EasyDNS link on the IMS & voice page, beside the EasyIMS link: its
// state, pairing, peer, heartbeat, the DNS manifest revision EasyDNS
// follows (GET /link/dns), the checks, link settings and unlink
// (GET/DELETE /link?kind=easydns). EasyDNS only reads: there is nothing to
// apply or approve, so the card has no changes or policy. The EasyDNS
// servers this core owns have their own card above it (EasyDNSCard).
import { useEffect, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import {
  ExternalLink,
  Globe,
  Link2,
  RefreshCw,
  Settings2,
  Unlink,
} from "lucide-react";
import { api, unwrap } from "@/lib/api";
import { useCan } from "@/lib/auth";
import {
  allChecks,
  checkTally,
  dnsScopes,
  heartbeatAge,
  peerChecks,
  peerStateInfo,
  remaining,
  scopeTitle,
} from "@/lib/link";
import { fmtRelative, fmtTime } from "@/lib/utils";
import {
  Badge,
  Button,
  Callout,
  Card,
  CardHeader,
  Confirm,
  ErrorBox,
  Tip,
} from "@/components/ui";
import { Cell, N, Split, SplitCard } from "@/components/overview/parts";
import { LinkSettingsDialog } from "./LinkSettingsDialog";
import { PairDialog } from "./PairDialog";
import { CheckRows, StateBadge, useLink } from "./parts";
import { EasyDNSCard } from "./EasyDNSCard";

const kind = "easydns";

export function DNSLinkCard() {
  const can = useCan();
  const manage = can("link.manage");
  const qc = useQueryClient();
  const q = useLink(kind);
  const v = q.data;
  const [pairing, setPairing] = useState(false);
  const [unlinking, setUnlinking] = useState(false);
  const [settings, setSettings] = useState(false);
  const [showAll, setShowAll] = useState(false);
  const [now, setNow] = useState(Date.now());
  useEffect(() => {
    if (v?.state !== "pairing") return;
    const t = setInterval(() => setNow(Date.now()), 1000);
    return () => clearInterval(t);
  }, [v?.state]);

  const done = () => void qc.invalidateQueries({ queryKey: ["link"] });
  const revoke = useMutation({
    mutationFn: () =>
      unwrap(
        api.DELETE("/link/pairing-codes", { params: { query: { kind } } }),
      ),
    onSuccess: (r) => {
      toast.success(
        r.revoked
          ? "The EasyDNS pairing link no longer works"
          : "No EasyDNS pairing link was open",
      );
      done();
    },
  });
  const unlink = useMutation({
    mutationFn: () =>
      unwrap(api.DELETE("/link", { params: { query: { kind } } })),
    onSuccess: () => {
      toast.success(
        "Unlinked: EasyDNS's token no longer works; this core's BIND serves its zones as before",
      );
      setUnlinking(false);
      done();
    },
  });
  const runChecks = useMutation({
    mutationFn: () =>
      unwrap(api.POST("/link/checks/run", { params: { query: { kind } } })),
    onSuccess: () => {
      toast.success("Checks run");
      done();
    },
  });

  if (q.error) return <ErrorBox error={q.error} />;
  if (!v) return null;

  const state = v.state;
  const info = peerStateInfo(kind, state);
  const linked = state !== "unlinked" && state !== "pairing";
  const dialogs = (
    <>
      <PairDialog open={pairing} onOpenChange={setPairing} kind={kind} />
      {linked && settings && (
        <LinkSettingsDialog
          open={settings}
          onOpenChange={setSettings}
          view={v}
        />
      )}
      <Confirm
        open={unlinking}
        onOpenChange={(o) => {
          setUnlinking(o);
          if (!o) unlink.reset();
        }}
        title={`Unlink EasyDNS${v.peer ? ` (${v.peer.name})` : ""}?`}
        confirmLabel="Unlink"
        danger
        loading={unlink.isPending}
        onConfirm={() => unlink.mutate()}
      >
        The link token stops working at once and EasyDNS stops following this
        core's DNS manifest. Nothing changes on this core: its own BIND keeps
        serving its zones. Whatever EasyDNS serves for this core stays there
        until it is removed on EasyDNS. Pair again at any time.
        <ErrorBox error={unlink.error} className="mt-2" />
      </Confirm>
    </>
  );

  // ------------------------------------------------------------ not linked
  if (!linked) {
    const left = remaining(v.pairing_expires_at, now);
    return (
      <>
        <EasyDNSCard />
        <Card>
          <CardHeader
            title={
              <span className="flex items-center gap-2">
                EasyDNS link <StateBadge state={state} kind={kind} />
              </span>
            }
            description="Pair this core with EasyDNS and EasyDNS serves this core's DNS centrally: it reads the zones, records and DNS clients this core's BIND has (the DNS manifest) and follows every deployment. EasyDNS only reads; nothing on this core changes. It links beside EasyIMS: each has its own link."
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
                  variant="outline"
                  onClick={() => setPairing(true)}
                >
                  <Link2 className="size-3.5" /> Pair with EasyDNS
                </Button>
              ))
            }
          />
          {(state === "pairing" || revoke.error) && (
            <div className="space-y-3 p-4">
              {state === "pairing" && (
                <Callout
                  tone="info"
                  title={
                    left.expired
                      ? "The pairing link expired"
                      : `Waiting for EasyDNS: the pairing link works for ${left.text} more`
                  }
                >
                  Paste the link on EasyDNS (add this core as a source). The
                  link was shown once when you made it; if you no longer have
                  it, revoke it and make a new one. Expires{" "}
                  {fmtTime(v.pairing_expires_at)}.
                </Callout>
              )}
              <ErrorBox error={revoke.error} />
            </div>
          )}
        </Card>
        {dialogs}
      </>
    );
  }

  // ------------------------------------------------------------ linked
  const peer = v.peer;
  const st = v.status;
  const sent = v.last_heartbeat?.sent_at ?? st?.last_heartbeat_at;
  const hb = heartbeatAge(sent, Date.now());
  const checks = allChecks(st?.checks, peerChecks(v.last_heartbeat?.status));
  const tally = checkTally(checks);
  const shown = showAll
    ? checks
    : checks.filter((c) => c.result === "fail" || c.result === "warn");
  return (
    <>
      <div className="space-y-4">
        <EasyDNSCard />
        {state === "unreachable" && (
          <Callout tone="warn" title="EasyDNS not heard from">
            {info.explain}
          </Callout>
        )}
        <SplitCard
          icon={<Globe />}
          title="EasyDNS link"
          badge={<StateBadge state={state} kind={kind} />}
          link={
            manage ? (
              <span className="flex items-center gap-1.5">
                <Button
                  size="sm"
                  variant="ghost"
                  onClick={() => setSettings(true)}
                >
                  <Settings2 className="size-3.5" /> Link settings
                </Button>
                <Button
                  size="sm"
                  variant="outline"
                  onClick={() => setUnlinking(true)}
                >
                  <Unlink className="size-3.5" /> Unlink
                </Button>
              </span>
            ) : undefined
          }
        >
          <Split className="grid-cols-2 lg:grid-cols-3 xl:grid-cols-5">
            <Cell
              label="EasyDNS"
              value={<span className="text-[17px]">{peer?.name ?? "—"}</span>}
              sub={
                <>
                  {peer?.version ? `version ${peer.version}` : "version —"} ·
                  link API v{(peer?.link_api ?? []).join(", v") || "—"}
                </>
              }
              tip="The paired EasyDNS: its host name (the link's service account is link:dns-<name>, role dns-link), the software version it reports and the link API versions it speaks."
              to={
                peer?.ui_url ? (
                  <a
                    href={peer.ui_url}
                    target="_blank"
                    rel="noreferrer"
                    className="inline-flex items-center gap-1 text-[12px] text-accent hover:underline"
                  >
                    Open EasyDNS <ExternalLink className="size-3" />
                  </a>
                ) : undefined
              }
            />
            <Cell
              label="Last heartbeat"
              value={hb ? fmtRelative(sent) : "none yet"}
              sub={
                hb?.late ? (
                  <N tone="warn">late: expected every 60 s</N>
                ) : (
                  "every 60 s from EasyDNS"
                )
              }
              tip="EasyDNS reports every 60 seconds (± 10) with its status and checks. After 3 minutes without one the link shows not heard from; nothing changes here."
              tone={hb ? (hb.late ? "warn" : "ok") : "warn"}
            />
            <Cell
              label="DNS manifest"
              value={st?.dns_revision != null ? `rev ${st.dns_revision}` : "—"}
              sub={st?.dns_etag ? `ETag ${st.dns_etag}` : "no core deployed"}
              tip="The revision of this core's DNS manifest (GET /link/dns): it goes up whenever a deployment changes a zone, a record or a DNS client. EasyDNS long-polls it and fetches each new revision; the heartbeat carries it too."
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
              tip={`What the link token may do: ${v.scopes.join(", ")}. ${dnsScopes[0].explain}`}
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
            title="EasyDNS link checks"
            description="This core's checks of its side of the EasyDNS link (deployed core, DNS manifest, clock), and EasyDNS's checks of its side from its last heartbeat."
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
      </div>
      {dialogs}
    </>
  );
}
