import { useEffect, useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "@/lib/api";
import { useLiveQuery } from "@/lib/live";
import { useCan } from "@/lib/auth";
import { epdgLive, epdgNodesBody, epdgNodesErrors } from "@/lib/hapage";
import { Badge, Button, Card, CardHeader, ErrorBox, Field, Input, Spinner } from "@/components/ui";
import { HelpLabel } from "@/components/ha/HAStatus";
import { useCluster } from "@/components/ha/HAStatus";

/**
 * EpdgNodesCard is the ePDG nodes' management addresses on the Settings tab:
 * where the core reads the ePDG pair's public role. Admins (ha.write) edit,
 * save and clear it; viewers read it. Each address shows what the cluster
 * model heard from it.
 */
export function EpdgNodesCard() {
  const qc = useQueryClient();
  const write = useCan()("ha.write");
  const view = useLiveQuery({ topic: "status:epdg", queryKey: ["ha-epdg"], queryFn: () => unwrap(api.GET("/ha/cluster/epdg")) });
  const cluster = useCluster();
  const saved = view.data?.nodes ?? [];
  const [vals, setVals] = useState(["", ""]);
  useEffect(() => setVals([saved[0] ?? "", saved[1] ?? ""]), [saved.join(",")]); // eslint-disable-line react-hooks/exhaustive-deps
  const save = useMutation({
    mutationFn: (nodes: string[]) => unwrap(api.PUT("/ha/cluster/epdg", { body: { nodes } })),
    onSuccess: () => {
      void qc.invalidateQueries({ queryKey: ["ha-epdg"] });
      void qc.invalidateQueries({ queryKey: ["ha-cluster"] });
    },
  });
  if (!view.data) return view.error ? <ErrorBox error={view.error} /> : <Spinner />;
  const errs = epdgNodesErrors(vals);
  const body = epdgNodesBody(vals);
  const dirty = body.join(",") !== saved.join(",");
  const live = cluster.data?.pairs.find((p) => p.kind === "epdg")?.nodes;
  return (
    <Card>
      <CardHeader
        title={<HelpLabel label="ePDG Nodes" help="epdg_nodes.address" />}
        description="Where the core reads the ePDG pair from: each node's management address."
        actions={<Badge tone={saved.length ? "ok" : "neutral"}>{saved.length ? `${saved.length} Of 2 Set` : "Not Set"}</Badge>}
      />
      <div className="space-y-3 px-4 py-3 text-[13px]">
        <div className="grid gap-3 sm:grid-cols-2">
          {[0, 1].map((i) => {
            const l = epdgLive(saved[i] ?? "", live);
            return (
              <Field key={i} label={`Node ${i === 0 ? "A" : "B"} Address`} error={errs[i] || undefined} hint="Address, or address:port (default port 7846).">
                <Input value={vals[i]} disabled={!write} placeholder="198.51.100.60" className="mono" onChange={(e) => setVals(vals.map((v, j) => (j === i ? e.target.value : v)))} />
                {saved[i] && l.text && (
                  <div className="mt-1 text-[12px]">
                    <HelpLabel label="Live Role:" help="epdg_nodes.live" /> <Badge tone={l.tone}>{l.text}</Badge>
                  </div>
                )}
              </Field>
            );
          })}
        </div>
        <ErrorBox error={save.error} />
        {write && (
          <div className="flex gap-2">
            <Button variant="primary" loading={save.isPending} disabled={!dirty || errs.some(Boolean)} onClick={() => save.mutate(body)}>
              Save Addresses
            </Button>
            <Button variant="outline" disabled={!dirty} onClick={() => setVals([saved[0] ?? "", saved[1] ?? ""])}>
              Discard
            </Button>
            <Button variant="outline" disabled={saved.length === 0} loading={save.isPending} onClick={() => save.mutate([])}>
              Clear
            </Button>
          </div>
        )}
      </div>
    </Card>
  );
}
