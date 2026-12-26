import { useEffect, useRef, useState } from "react";
import { Link } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { PackageCheck, Power, RefreshCw } from "lucide-react";
import { api, unwrap } from "@/lib/api";
import { useCan } from "@/lib/auth";
import { useCoreOverview } from "@/components/overview/data";
import {
  osPolicyWarning,
  osUpdatePending,
  osUpdateSummary,
  rebootPending,
  rebootReason,
  restartableCount,
} from "@/lib/osupdates";
import {
  POLL_INTERVAL_MS,
  countText,
  nextWatch,
  rebootConfirmed,
  rebootImpact,
  startWatch,
  watchMessage,
  type RebootWatch,
} from "@/lib/reboot";
import {
  Badge,
  Button,
  Callout,
  Card,
  CardHeader,
  Confirm,
  ErrorBox,
  Field,
  Input,
  Spinner,
  Table,
  Td,
  Th,
} from "@/components/ui";
import { withBase } from "@/lib/base";
import { ShutdownButton, SwitchFirst, UpdateRun, usePowerRole } from "@/components/system/OSPower";
import { powerBody } from "@/lib/ossettings";

/** useOSUpdates reads GET /system/os-updates (needs system.read). */
export function useOSUpdates() {
  const can = useCan();
  return useQuery({
    queryKey: ["os-updates"],
    queryFn: () => unwrap(api.GET("/system/os-updates")),
    enabled: can("system.read"),
    staleTime: 60_000,
    refetchInterval: 300_000,
  });
}

/**
 * OSUpdatesBanner is the Overview's one-line notice; nothing when the host
 * has nothing pending.
 */
export function OSUpdatesBanner() {
  const can = useCan();
  const q = useOSUpdates();
  if (!q.data) return null;
  const warn = osPolicyWarning(q.data);
  if (!osUpdatePending(q.data) && !warn) return null;
  return (
    <Callout tone="warn" title="Operating system updates are waiting for you" className="mb-4">
      {osUpdatePending(q.data) && (
        <p>
          Ubuntu installed updates on its own, and EasyOpen5GS holds back every restart so no phone drops at a random
          hour: {osUpdateSummary(q.data)}.{" "}
          <Link to="/system" className="text-accent hover:underline">
            Choose when on System
          </Link>
          .
        </p>
      )}
      {rebootPending(q.data) && can("system.power") && (
        <p>
          A reboot is pending.{" "}
          <Link to="/system" className="text-accent hover:underline">
            Reboot the host from System, Operating system updates
          </Link>
          .
        </p>
      )}
      {warn && <p>{warn}</p>}
    </Callout>
  );
}

/**
 * OSUpdatesCard (System, Host) shows what waits for a restart or reboot and
 * restarts the affected services when the operator says so.
 */
export function OSUpdatesCard() {
  const can = useCan();
  const qc = useQueryClient();
  const q = useOSUpdates();
  const [confirm, setConfirm] = useState(false);
  const [jobId, setJobId] = useState<number>();
  const restart = useMutation({
    mutationFn: () =>
      unwrap(
        api.POST("/system/os-updates/restart", {
          body: { acknowledge: true, reason: "Operator restarted services on outdated libraries" },
        }),
      ),
    onSuccess: (r) => {
      setConfirm(false);
      setJobId(r.job_id);
      void qc.invalidateQueries({ queryKey: ["os-updates"] });
      void qc.invalidateQueries({ queryKey: ["services"] });
    },
  });
  const [rebootOpen, setRebootOpen] = useState(false);
  const [rebootAt, setRebootAt] = useState<number>();
  const d = q.data;
  const canRestart = can("services.control");
  const canReboot = can("system.power");
  const pendingReboot = d ? rebootPending(d) : false;
  const n = d ? restartableCount(d) : 0;
  const warn = d ? osPolicyWarning(d) : "";
  return (
    <Card>
      <CardHeader
        title="Operating system updates"
        description="Ubuntu installs security updates by itself, but never restarts a service or reboots the host on its own: a restart drops every attached phone. What an update leaves waiting is listed here, and you choose when to act."
        actions={
          <Button
            title="Run needrestart again now (list only; nothing is restarted)"
            loading={q.isFetching}
            onClick={() => void q.refetch()}
          >
            <RefreshCw className="size-3.5" /> Check now
          </Button>
        }
      />
      <div className="space-y-3 px-4 pb-4 text-[13px]">
        {!d ? (
          q.error ? <ErrorBox error={q.error} /> : <Spinner />
        ) : (
          <>
            {warn && <Callout tone="warn" title="Update policy not in place">{warn}</Callout>}
            {d.needrestart_missing && (
              <Callout tone="warn" title="needrestart is not installed">
                Without it the services on outdated libraries cannot be listed. Run install.sh again.
              </Callout>
            )}
            {d.error && <Callout tone="err" title="The check failed">{d.error}</Callout>}
            {!osUpdatePending(d) && !d.error && !d.needrestart_missing ? (
              <p className="flex items-center gap-2 text-fg-muted">
                <PackageCheck className="size-4 text-ok" /> Nothing is waiting: every service runs the installed
                libraries and no reboot is pending.
              </p>
            ) : (
              <p>{osUpdateSummary(d)}.</p>
            )}
            {d.units.length > 0 && (
              <Table>
                <thead>
                  <tr>
                    <Th>Service</Th>
                    <Th>Why it is listed</Th>
                    <Th>Restart action</Th>
                  </tr>
                </thead>
                <tbody>
                  {d.units.map((u) => (
                    <tr key={u.unit}>
                      <Td className="mono">{u.unit}</Td>
                      <Td className="text-fg-muted">{u.why}</Td>
                      <Td>
                        {u.restartable ? (
                          <Badge tone="warn">included</Badge>
                        ) : (
                          <span className="text-fg-muted">{u.note}</span>
                        )}
                      </Td>
                    </tr>
                  ))}
                </tbody>
              </Table>
            )}
            {pendingReboot && (
              <Callout tone="info" title="A reboot is pending">
                {rebootReason(d)}. The host never reboots by itself: every phone drops during a reboot, so choose
                when.{" "}
                {canReboot ? (
                  <Button variant="danger" className="mt-2" onClick={() => setRebootOpen(true)}>
                    <Power className="size-3.5" /> Reboot host
                  </Button>
                ) : (
                  "Rebooting needs the system.power permission."
                )}
              </Callout>
            )}
            {n > 0 && (
              <div className="flex flex-wrap items-center gap-3">
                <Button
                  variant="danger"
                  disabled={!canRestart}
                  title={canRestart ? undefined : "Needs the services.control permission"}
                  onClick={() => setConfirm(true)}
                >
                  Restart affected services now
                </Button>
                <span className="text-fg-muted">
                  Restarts {n} service{n === 1 ? "" : "s"} one by one, databases first, and stops at the first
                  failure. Phones drop and must re-attach.
                </span>
              </div>
            )}
            {jobId && (
              <p className="text-fg-muted">
                Restart started:{" "}
                <Link to="/jobs/$id" params={{ id: String(jobId) }} className="text-accent hover:underline">
                  Job {jobId}
                </Link>
                .
              </p>
            )}
            <ErrorBox error={restart.error} />
            {canReboot && !pendingReboot && (
              <div className="flex flex-wrap items-center gap-3">
                <Button variant="danger" onClick={() => setRebootOpen(true)}>
                  <Power className="size-3.5" /> Reboot host
                </Button>
                <span className="text-fg-muted">No reboot is pending. Every phone drops during a reboot.</span>
              </div>
            )}
            {can("system.write") || can("system.read") ? <UpdateRun /> : null}
            {canReboot && (
              <div className="flex flex-wrap items-center gap-3">
                <ShutdownButton />
                <span className="text-fg-muted">The host stays off until the hypervisor starts it again.</span>
              </div>
            )}
            <p className="text-xs text-fg-muted">
              The policy lives in /etc/needrestart/conf.d/50-easyopen5gs.conf and
              /etc/apt/apt.conf.d/52easyopen5gs-os-updates; install.sh restores them. Services EasyOpen5GS does not
              manage (dbus, logind) and FRR are listed but left out of the action.
            </p>
          </>
        )}
      </div>
      <Confirm
        open={confirm}
        onOpenChange={setConfirm}
        title="Restart the affected services?"
        confirmLabel="Restart now"
        danger
        loading={restart.isPending}
        onConfirm={() => restart.mutate()}
      >
        <p>
          This restarts {n} service{n === 1 ? "" : "s"} in dependency order: {d?.restart_order.join(", ")}.
        </p>
        <p className="mt-2 font-medium text-warn">
          Every attached phone loses its session and must re-attach. Calls and data sessions drop.
        </p>
      </Confirm>
      {canReboot && (
        <RebootDialog
          open={rebootOpen}
          onOpenChange={setRebootOpen}
          status={d}
          onScheduled={() => {
            setRebootOpen(false);
            setRebootAt(Date.now());
          }}
        />
      )}
      {rebootAt !== undefined && <RebootOverlay startedAt={rebootAt} />}
    </Card>
  );
}

/**
 * RebootDialog asks the operator to confirm a host reboot: why one is pending,
 * what it drops (read from the core's live status), an optional reason, and the
 * word "reboot" typed in before "Reboot now" is enabled.
 */
function RebootDialog({
  open,
  onOpenChange,
  status,
  onScheduled,
}: {
  open: boolean;
  onOpenChange: (v: boolean) => void;
  status: ReturnType<typeof useOSUpdates>["data"];
  onScheduled: () => void;
}) {
  const can = useCan();
  const [typed, setTyped] = useState("");
  const [reason, setReason] = useState("");
  const overview = useCoreOverview(open && can("config.read"));
  const impact = rebootImpact(overview.data?.status.ran);
  const role = usePowerRole();
  const [first, setFirst] = useState(true);
  const reboot = useMutation({
    mutationFn: () => unwrap(api.POST("/system/reboot", { body: powerBody(role.data, first, reason) })),
    onSuccess: onScheduled,
  });
  useEffect(() => {
    if (!open) {
      setTyped("");
      setReason("");
      reboot.reset();
    }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [open]);
  return (
    <Confirm
      open={open}
      onOpenChange={onOpenChange}
      title="Reboot the host?"
      confirmLabel="Reboot now"
      danger
      loading={reboot.isPending}
      confirmDisabled={!rebootConfirmed(typed)}
      onConfirm={() => reboot.mutate()}
    >
      <p>{status && rebootPending(status) ? `A reboot is pending: ${rebootReason(status)}.` : "No reboot is pending."}</p>
      <ul className="mt-2 list-disc pl-5">
        <li>Connected UEs: {countText(impact.ues)}</li>
        <li>Active sessions: {countText(impact.sessions)}</li>
        <li>Connected radios (eNBs and gNBs): {countText(impact.radios)}</li>
      </ul>
      <p className="mt-2 font-medium text-warn">
        Every UE loses its data sessions and calls, and every eNB and gNB reconnects. The web UI is unavailable until
        the host is back, usually one to two minutes.
      </p>
      <SwitchFirst role={role.data} value={first} onChange={setFirst} />
      <div className="mt-3 space-y-3">
        <Field label="Reason (optional)" hint="Recorded in the audit log.">
          <Input value={reason} maxLength={200} onChange={(e) => setReason(e.target.value)} />
        </Field>
        <Field label="Type reboot to confirm">
          <Input value={typed} autoComplete="off" onChange={(e) => setTyped(e.target.value)} />
        </Field>
      </div>
      <ErrorBox error={reboot.error} className="mt-3" />
    </Confirm>
  );
}

/**
 * RebootOverlay covers the page while the host reboots. It polls /healthz (the
 * unauthenticated liveness endpoint) every 3 s: first until it fails, then
 * until it answers again, then reloads the page.
 */
function RebootOverlay({ startedAt }: { startedAt: number }) {
  const [watch, setWatch] = useState<RebootWatch>(startWatch);
  const state = useRef<RebootWatch>(startWatch);
  useEffect(() => {
    let stop = false;
    const tick = async () => {
      let ok = false;
      try {
        const c = new AbortController();
        const t = setTimeout(() => c.abort(), 2_500);
        const r = await fetch(withBase("/healthz"), { cache: "no-store", signal: c.signal });
        clearTimeout(t);
        ok = r.ok;
      } catch {
        ok = false;
      }
      if (stop) return;
      state.current = nextWatch(state.current, ok, Date.now() - startedAt);
      setWatch(state.current);
      if (state.current.phase === "back") {
        setTimeout(() => window.location.reload(), 1_500);
      } else if (state.current.phase !== "gave_up") {
        timer = setTimeout(() => void tick(), POLL_INTERVAL_MS);
      }
    };
    let timer = setTimeout(() => void tick(), POLL_INTERVAL_MS);
    return () => {
      stop = true;
      clearTimeout(timer);
    };
  }, [startedAt]);
  return (
    <div
      role="alertdialog"
      aria-live="polite"
      className="fixed inset-0 z-[100] flex flex-col items-center justify-center gap-3 bg-[rgb(2_6_23/0.85)] text-center text-fg"
    >
      <h2 className="text-lg font-semibold">Rebooting the host…</h2>
      <p className="flex items-center gap-2 text-sm text-fg-muted">
        {watch.phase !== "gave_up" && watch.phase !== "back" && <Spinner />}
        {watchMessage(watch)}
      </p>
    </div>
  );
}
