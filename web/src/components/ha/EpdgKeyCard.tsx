import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { api, unwrap } from "@/lib/api";
import { useLiveQuery } from "@/lib/live";
import { useCan } from "@/lib/auth";
import { EPDG_KEY_COMMAND, epdgKeyError, epdgKeyState, epdgKeyValid, normEpdgKey } from "@/lib/hapage";
import { Badge, Button, Card, CardHeader, Confirm, ErrorBox, Field, Input, Spinner } from "@/components/ui";
import { HelpLabel, Rows, useCluster } from "@/components/ha/HAStatus";
import { Code } from "@/components/ha/HAActions";

/**
 * EpdgKeyCard is the ePDG switchover key on the Settings tab: whether this
 * core holds the key (its ID, never the key), whether it matches the ePDG
 * pair's, and, with ha.write, setting, replacing or removing it. The pasted
 * key is sent once and never rendered back.
 */
export function EpdgKeyCard() {
  const qc = useQueryClient();
  const write = useCan()("ha.write");
  const view = useLiveQuery({ topic: "status:epdg", queryKey: ["ha-epdg"], queryFn: () => unwrap(api.GET("/ha/cluster/epdg")) });
  const cluster = useCluster();
  const [key, setKey] = useState("");
  const [rm, setRm] = useState(false);
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: ["ha-epdg"] });
    void qc.invalidateQueries({ queryKey: ["ha-cluster"] });
  };
  const save = useMutation({
    mutationFn: () => unwrap(api.PUT("/ha/cluster/epdg/switchover-key", { body: { key: normEpdgKey(key) } })),
    onSuccess: () => {
      setKey("");
      refresh();
    },
  });
  const remove = useMutation({
    mutationFn: () => unwrap(api.DELETE("/ha/cluster/epdg/switchover-key")),
    onSuccess: () => {
      setRm(false);
      refresh();
    },
  });
  if (!view.data) return view.error ? <ErrorBox error={view.error} /> : <Spinner />;
  const sk = view.data.switchover_key;
  const pair = cluster.data?.pairs.find((p) => p.kind === "epdg");
  const st = epdgKeyState(sk, pair?.switch);
  const err = epdgKeyError(key);
  return (
    <Card>
      <CardHeader
        title={<HelpLabel label="ePDG Switchover Key" help="epdg_key.state" />}
        description="Lets this core switch the ePDG pair from any product's HA diagram."
        actions={<Badge tone={st.tone}>{!sk.set ? "Not Set" : st.match === "mismatch" ? "Does Not Match" : "Set"}</Badge>}
      />
      <Rows
        rows={[
          ["Switchover Key", st.text, "epdg_key.state"],
          ["Key ID", sk.set && sk.key_id ? <span className="mono text-[12px]">{sk.key_id}</span> : "Not Set", "epdg_key.key_id"],
          ["Matches The ePDG", <Badge key="m" tone={st.tone}>{st.matchText}</Badge>, "epdg_key.match"],
        ]}
      />
      {write && (
        <div className="space-y-3 border-t border-line px-4 py-3 text-[13px]">
          <Field
            label={sk.set ? "Replace Key" : "Set Key"}
            error={err || undefined}
            hint={
              <>
                On an ePDG node, as root, run <Code>{EPDG_KEY_COMMAND}</Code>. It prints "Switchover Key" (64 hex characters) and "Key ID"; paste the key here. It is stored in the
                core's secret store and never shown again.
              </>
            }
          >
            <Input
              type="password"
              autoComplete="off"
              spellCheck={false}
              value={key}
              onChange={(e) => setKey(e.target.value)}
              className="mono"
              aria-label="Switchover Key"
              placeholder="64 hex characters"
            />
          </Field>
          <ErrorBox error={save.error} />
          {save.isSuccess && save.data && <p className="text-ok">Saved. Key ID: <span className="mono">{save.data.switchover_key.key_id}</span></p>}
          <div className="flex gap-2">
            <Button variant="primary" loading={save.isPending} disabled={!epdgKeyValid(key)} onClick={() => save.mutate()}>
              {sk.set ? "Replace Key" : "Save Key"}
            </Button>
            {sk.set && (
              <Button variant="outline" onClick={() => setRm(true)}>
                Remove Key
              </Button>
            )}
          </div>
        </div>
      )}
      <Confirm open={rm} onOpenChange={(v) => { setRm(v); if (!v) remove.reset(); }} title="Remove the ePDG switchover key?" confirmLabel="Remove Key" danger loading={remove.isPending} onConfirm={() => remove.mutate()}>
        <p>This core can no longer switch the ePDG pair over. The ePDG pair keeps running and stays readable; set the key again to switch it from here.</p>
        <ErrorBox error={remove.error} className="mt-3" />
      </Confirm>
    </Card>
  );
}
