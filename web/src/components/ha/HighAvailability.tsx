import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ArrowLeftRight, ShieldCheck, Wrench } from "lucide-react";
import { api, unwrap } from "@/lib/api";
import { useCan } from "@/lib/auth";
import { switchoverBlock, switchoverWarning, SWITCHOVER_SECONDS, type HAStatusLike } from "@/lib/ha";
import { Button, Callout, Card, CardHeader, Confirm, ErrorBox, Spinner, Tip } from "@/components/ui";
import { HAStatusView } from "@/components/ha/HAStatus";

/** The role of this node and whether it is paired (public; the System page shows the tab only when paired). */
export function useHARole() {
  return useQuery({
    queryKey: ["ha-role"],
    queryFn: () => unwrap(api.GET("/ha/role")),
    staleTime: 30_000,
  });
}

/** The High availability tab of the System page. */
export function HighAvailabilityTab() {
  const qc = useQueryClient();
  const can = useCan();
  const write = can("ha.write");
  const q = useQuery({
    queryKey: ["ha-status"],
    queryFn: () => unwrap(api.GET("/ha/status")),
    refetchInterval: 3_000,
  });
  const refresh = (d: unknown) => qc.setQueryData(["ha-status"], d);
  const [confirm, setConfirm] = useState(false);
  const [fence, setFence] = useState<{ ok: boolean; detail: string }>();
  const switchover = useMutation({
    mutationFn: () => unwrap(api.POST("/ha/switchover")),
    onSuccess: () => {
      setConfirm(false);
      void qc.invalidateQueries({ queryKey: ["ha-status"] });
    },
  });
  const maintenance = useMutation({
    mutationFn: (on: boolean) => unwrap(api.POST("/ha/maintenance", { body: { on } })),
    onSuccess: refresh,
  });
  const fenceTest = useMutation({
    mutationFn: () => unwrap(api.POST("/ha/fence-test")),
    onSuccess: setFence,
  });
  if (!q.data) return q.error ? <ErrorBox error={q.error} /> : <Spinner />;
  const body = q.data;
  if (!body.paired)
    return <Callout tone="info">This host is a single node: it is not part of a high-availability pair.</Callout>;
  const s = body.status as unknown as HAStatusLike;
  const block = switchoverBlock(s);
  return (
    <div className="space-y-5">
      <Card>
        <CardHeader
          title="Controls"
          description="A switchover moves the core to the other node: this node demotes and the standby takes over once its data is current."
          actions={
            write ? (
              <>
                <Tip content={block ?? "Hand the core over to the standby node"}>
                  <span>
                    <Button variant="primary" disabled={!!block} onClick={() => setConfirm(true)}>
                      <ArrowLeftRight className="size-3.5" /> Switch over
                    </Button>
                  </span>
                </Tip>
                <Button loading={maintenance.isPending} onClick={() => maintenance.mutate(!s.maintenance)}>
                  <Wrench className="size-3.5" /> {s.maintenance ? "Maintenance off" : "Maintenance on"}
                </Button>
                <Button loading={fenceTest.isPending} onClick={() => fenceTest.mutate()}>
                  <ShieldCheck className="size-3.5" /> Test fencing
                </Button>
              </>
            ) : undefined
          }
        />
        <div className="space-y-3 px-4 py-3 text-[13px]">
          {!write && <p className="text-fg-muted">Switching over, maintenance mode and the fencing test need the ha.write permission (admin role).</p>}
          {s.maintenance && (
            <Callout tone="warn">
              Maintenance mode is on: the controller makes no automatic failover. Turn it off when the work is done.
            </Callout>
          )}
          {fence && <Callout tone={fence.ok ? "info" : "warn"}>Fencing test: {fence.detail}</Callout>}
          <ErrorBox error={switchover.error ?? maintenance.error ?? fenceTest.error} />
          {switchover.data && !switchover.data.accepted && (
            <Callout tone="warn">The switchover was refused: {switchover.data.reason}</Callout>
          )}
          {switchover.data?.accepted && <Callout tone="info">Switchover started. {switchover.data.reason}</Callout>}
        </div>
      </Card>
      <HAStatusView body={body} />
      <Confirm
        open={confirm}
        onOpenChange={(v) => {
          setConfirm(v);
          if (!v) switchover.reset();
        }}
        title="Switch over to the other node?"
        confirmLabel="Switch over"
        danger
        loading={switchover.isPending}
        onConfirm={() => switchover.mutate()}
      >
        <p>{switchoverWarning(SWITCHOVER_SECONDS)}</p>
        <ErrorBox error={switchover.error} className="mt-3" />
      </Confirm>
    </div>
  );
}
