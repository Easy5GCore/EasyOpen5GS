import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { useLiveQuery } from "@/lib/live";
import { useCan } from "@/lib/auth";
import { EPDG_KEY_COMMAND, epdgKeyError, epdgKeyState, epdgKeyValid, normEpdgKey } from "@/lib/hapage";
import { Badge, Button, Card, CardHeader, Confirm, ErrorBox, Field, Input, Spinner } from "@/components/ui";
import { HelpLabel, Rows, useCluster } from "@/components/ha/HAStatus";
import { Code } from "@/components/ha/HAActions";
import { ROLE_PAIRS, type RolePairKind } from "@/components/ha/rolePairs";

/**
 * EpdgKeyCard is the ePDG switchover key on the Settings tab: whether this
 * core holds the key (its ID, never the key), whether it matches the ePDG
 * pair's, and, with ha.write, setting, replacing or removing it (pair="agw":
 * the Wi-Fi gateway pair's own key, the same way). The pasted key is sent
 * once and never rendered back.
 */
export function EpdgKeyCard({ pair = "epdg" }: { pair?: RolePairKind }) {
  const c = ROLE_PAIRS[pair];
  const qc = useQueryClient();
  const write = useCan()("ha.write");
  const view = useLiveQuery({ topic: c.topic, queryKey: [c.queryKey], queryFn: c.get });
  const cluster = useCluster();
  const [key, setKey] = useState("");
  const [rm, setRm] = useState(false);
  const refresh = () => {
    void qc.invalidateQueries({ queryKey: [c.queryKey] });
    void qc.invalidateQueries({ queryKey: ["ha-cluster"] });
  };
  const save = useMutation({
    mutationFn: () => c.putKey(normEpdgKey(key)),
    onSuccess: () => {
      setKey("");
      refresh();
    },
  });
  const remove = useMutation({
    mutationFn: () => c.deleteKey(),
    onSuccess: () => {
      setRm(false);
      refresh();
    },
  });
  if (!view.data) return view.error ? <ErrorBox error={view.error} /> : <Spinner />;
  const sk = view.data.switchover_key;
  const st = epdgKeyState(sk, cluster.data?.pairs.find((p) => p.kind === pair)?.switch, c.title);
  const err = epdgKeyError(key);
  return (
    <Card>
      <CardHeader
        title={<HelpLabel label={`${c.title} Switchover Key`} help={`${c.keyHelp}.state`} />}
        description={`Lets this core switch ${c.thePair} from any product's HA diagram.`}
        actions={<Badge tone={st.tone}>{!sk.set ? "Not Set" : st.match === "mismatch" ? "Does Not Match" : "Set"}</Badge>}
      />
      <Rows
        rows={[
          ["Switchover Key", st.text, `${c.keyHelp}.state`],
          ["Key ID", sk.set && sk.key_id ? <span className="mono text-[12px]">{sk.key_id}</span> : "Not Set", `${c.keyHelp}.key_id`],
          [`Matches The ${c.title}`, <Badge key="m" tone={st.tone}>{st.matchText}</Badge>, `${c.keyHelp}.match`],
        ]}
      />
      {write && (
        <div className="space-y-3 border-t border-line px-4 py-3 text-[13px]">
          <Field
            label={sk.set ? "Replace Key" : "Set Key"}
            error={err || undefined}
            hint={
              <>
                On {c.aNode}, as root, run <Code>{EPDG_KEY_COMMAND}</Code>. It prints "Switchover Key" (64 hex characters) and "Key ID"; paste the key here. It is stored in the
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
      <Confirm open={rm} onOpenChange={(v) => { setRm(v); if (!v) remove.reset(); }} title={`Remove the ${c.title} switchover key?`} confirmLabel="Remove Key" danger loading={remove.isPending} onConfirm={() => remove.mutate()}>
        <p>
          This core can no longer switch {c.thePair} over. The pair keeps running and stays readable; set the key again to switch it from here.
        </p>
        <ErrorBox error={remove.error} className="mt-3" />
      </Confirm>
    </Card>
  );
}
