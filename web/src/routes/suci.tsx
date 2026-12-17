// SUCI keys: the 5G home-network keys the UDM uses to reveal the identity a
// SIM conceals in its SUCI. Keys are generated, imported, retired and
// deleted in the core draft (/core/suci), then reviewed and deployed like
// any core change (POST /core/preview, /core/deploy), with the core's
// history for rollback.
import { useState } from "react";
import { Link } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { FileDiff, FileJson, KeyRound, Play, Plus, ShieldCheck, Undo2, Upload } from "lucide-react";
import { useCan } from "@/lib/auth";
import { api, unwrap, type Schemas } from "@/lib/api";
import { liveSummary, PROFILES } from "@/lib/suci";
import { Page } from "@/components/layout/AppShell";
import { Badge, Button, Callout, Card, CardHeader, Dot, ErrorBox, PageActionBar, PageHeader, Segmented, Spinner, Table, Td, Th } from "@/components/ui";
import { HistoryButton } from "@/components/history/SettingsHistory";
import { DeployStep, ReviewStep } from "@/components/core/CoreDeploy";
import { KeyCard } from "@/components/suci/KeyCard";
import { DeleteConfirm, GenerateDialog, ImportDialog, LabelDialog, RetireConfirm } from "@/components/suci/KeyDialogs";
import { SimProgramming } from "@/components/suci/SimProgramming";

type Tab = "keys" | "sim" | "review" | "deploy";
type State = Schemas["CoreSUCIState"];

const tabs: { key: Tab; title: string; icon: typeof KeyRound }[] = [
  { key: "keys", title: "Keys", icon: KeyRound },
  { key: "sim", title: "SIM programming", icon: FileJson },
  { key: "review", title: "Review", icon: FileDiff },
  { key: "deploy", title: "Deploy", icon: Play },
];

/** The words of "how it works": every term the page uses. */
const explain: { term: string; text: string }[] = [
  {
    term: "SUPI and SUCI",
    text: "A SIM's permanent identity (SUPI, the IMSI) must not travel over the air in clear. A 5G phone sends a SUCI instead: the MSIN part of the IMSI encrypted with the operator's public key, plus the key ID and the scheme used. Only the UDM, which holds the private key, can reveal the SUPI (TS 33.501 §6.12).",
  },
  {
    term: "Home-network key",
    text: "A key pair of this network. The public half goes on every SIM; the private half stays on this host, where the UDM reads it. Anyone holding the private key can reveal every SUCI made with its public key, so the Open5GS sample keys, whose private halves are public, are never used.",
  },
  {
    term: "Profile A and profile B",
    text: `The two ECIES profiles of TS 33.501 Annex C. ${PROFILES[1].help} ${PROFILES[2].help} Phones support both; some SIMs that compute the SUCI themselves support only one: ask the SIM vendor.`,
  },
  {
    term: "Key ID",
    text: "The home network public key identifier, 1 to 254. The phone sends it in every SUCI so the UDM knows which private key to use. Several keys can be loaded at once, which is what makes rotation possible.",
  },
  {
    term: "Rotation",
    text: "Add a key with a new ID, deploy it, program new SIMs (and reprogram old ones) with it, then retire the old key once no SIM uses it. A key is never replaced in place: SIMs already in the field would stop registering.",
  },
  {
    term: "Retire and delete",
    text: "A retired key stays stored but the UDM no longer loads it: SIMs still using it can't register on 5G (4G is not affected). Reinstate undoes it. Deleting a retired key removes its private key for good.",
  },
];

export function SUCIPage() {
  const can = useCan();
  const writable = can("suci.keys");
  const canDeploy = can("config.write");
  const qc = useQueryClient();
  const st = useQuery({ queryKey: ["suci"], queryFn: () => unwrap(api.GET("/core/suci")) });
  const [tab, setTab] = useState<Tab>("keys");
  const [simKey, setSimKey] = useState(0);
  const [jobId, setJobId] = useState<number>();
  const [dialog, setDialog] = useState<{ kind: "generate" | "import" | "label" | "retire" | "delete"; id?: number }>();

  const settle = (s: State) => {
    qc.setQueryData(["suci"], s);
    void qc.invalidateQueries({ queryKey: ["core-site"] });
    void qc.invalidateQueries({ queryKey: ["suci-sim-data"] });
  };
  const done = (msg: string) => (s: State) => {
    settle(s);
    setDialog(undefined);
    toast.success(msg);
  };
  const generate = useMutation({
    mutationFn: (b: { scheme: number; id?: number; label?: string }) => unwrap(api.POST("/core/suci/keys", { body: { ...b, scheme: b.scheme as 1 | 2 } })),
    onSuccess: (r) => done(`Key ${r.key_id} generated. Review & deploy to load it.`)(r.state),
  });
  const imp = useMutation({
    mutationFn: (b: { scheme?: number; id?: number; label?: string; private_key: string }) =>
      unwrap(api.POST("/core/suci/keys/import", { body: { ...b, scheme: b.scheme as 0 | 1 | 2 | undefined } })),
    onSuccess: (r) => done(`Key ${r.key_id} imported. Review & deploy to load it.`)(r.state),
  });
  const act = useMutation({
    mutationFn: ({ kind, id, label }: { kind: "retire" | "reinstate" | "delete" | "label" | "discard" | "defaults"; id?: number; label?: string }) => {
      const path = { params: { path: { id: id ?? 0 } } };
      switch (kind) {
        case "retire":
          return unwrap(api.POST("/core/suci/keys/{id}/retire", { ...path, body: { acknowledge: true } }));
        case "reinstate":
          return unwrap(api.POST("/core/suci/keys/{id}/reinstate", path));
        case "delete":
          return unwrap(api.DELETE("/core/suci/keys/{id}", path));
        case "label":
          return unwrap(api.PUT("/core/suci/keys/{id}", { ...path, body: { label: label ?? "" } }));
        case "discard":
          return unwrap(api.POST("/core/suci/discard"));
        case "defaults":
          return unwrap(api.POST("/core/suci/keys/defaults"));
      }
    },
    onSuccess: (s, v) =>
      done(
        {
          retire: `Key ${v.id} retired in the draft.`,
          reinstate: `Key ${v.id} reinstated in the draft.`,
          delete: `Key ${v.id} deleted from the draft.`,
          label: "Label saved.",
          discard: "Key changes discarded.",
          defaults: "Keys generated. Review & deploy to load them.",
        }[v.kind],
      )(s),
    onError: (e) => toast.error((e as Error).message),
  });
  const deploy = useMutation({
    mutationFn: (ack: string[]) => unwrap(api.POST("/core/deploy", { body: { acknowledge_risks: ack } })),
    onSuccess: (r) => {
      setJobId(r.job_id);
      setTab("deploy");
      void qc.invalidateQueries({ queryKey: ["suci"] });
      void qc.invalidateQueries({ queryKey: ["core-site"] });
    },
  });

  if (!st.data) {
    return (
      <Page>
        <ErrorBox error={st.error} />
        {!st.error && <Spinner />}
      </Page>
    );
  }
  const s = st.data;
  const keys = s.keys;
  const taken = keys.map((k) => k.id);
  const busy = act.isPending || generate.isPending || imp.isPending;
  const live = liveSummary(s.live);
  const errors = s.problems.filter((p) => p.severity === "error");
  const sel = dialog?.id !== undefined ? keys.find((k) => k.id === dialog.id) : undefined;

  return (
    <Page>
      <PageHeader
        icon={<KeyRound className="size-4.5" />}
        title="SUCI keys"
        description="The home-network keys the UDM uses to reveal the identity a 5G SIM conceals (its SUCI). Private keys never leave this host. Changes go to the core draft; nothing is live until you deploy."
        actions={<HistoryButton kind="core" />}
      />

      {s.live.published_in_use && (
        <Callout tone="err" title="The UDM loads public sample keys" className="mb-4">
          Key{s.live.keys.filter((k) => k.published).length === 1 ? "" : "s"}{" "}
          {s.live.keys
            .filter((k) => k.published)
            .map((k) => k.id)
            .join(", ")}{" "}
          in the running configuration {s.live.keys.filter((k) => k.published).length === 1 ? "is a sample key" : "are sample keys"} shipped with
          Open5GS: their private halves are public, so anyone can reveal the identity of SIMs using them. Review & deploy loads this plan's own keys
          instead. SIMs programmed with the sample keys must be reprogrammed.
        </Callout>
      )}
      {!s.has_plan && (
        <Callout tone="info" title="Set up the core first" className="mb-4">
          The keys are part of the core plan. <Link to="/core" className="text-accent hover:underline">Core setup</Link> creates a profile A and a
          profile B key when you first save it.
        </Callout>
      )}
      {s.has_plan && keys.length === 0 && (
        <Callout tone="warn" title="No home-network keys yet" className="mb-4">
          <p>This plan has no keys; the next deployment creates a profile A key 1 and a profile B key 2. Create them now to see their public keys.</p>
          {writable && (
            <Button size="sm" className="mt-2" variant="primary" loading={act.isPending} onClick={() => act.mutate({ kind: "defaults" })}>
              <Plus className="size-3.5" /> Create the keys
            </Button>
          )}
        </Callout>
      )}
      {s.has_plan && !s.has_5g && (
        <Callout tone="info" className="mb-4">
          This core is 4G only: 4G SIMs send their IMSI and never use these keys. They are kept ready for when 5G is turned on in Core setup.
        </Callout>
      )}
      {s.problems.length > 0 && tab !== "review" && tab !== "deploy" && (
        <Callout tone={errors.length ? "warn" : "info"} title={`The key draft has ${s.problems.length === 1 ? "a problem" : `${s.problems.length} problems`}`} className="mb-4">
          <ul className="list-disc pl-5">
            {s.problems.map((p) => (
              <li key={p.field + p.message}>{p.message}</li>
            ))}
          </ul>
        </Callout>
      )}
      {s.draft_differs && s.other_changes && (
        <Callout tone="info" className="mb-4">
          The core draft also holds undeployed changes from <Link to="/core" className="text-accent hover:underline">Core setup</Link>: deploying
          applies them together with the keys.
        </Callout>
      )}
      <ErrorBox error={act.error} className="mb-4" />

      <div className="mb-4 flex justify-center">
        <Segmented<Tab>
          value={tab}
          onChange={setTab}
          options={tabs.map((t) => {
            const Icon = t.icon;
            return {
              value: t.key,
              disabled: (t.key === "deploy" && !jobId) || (t.key === "review" && (!canDeploy || !s.has_plan)) || (deploy.isPending && t.key !== tab),
              label: (
                <>
                  <Icon className="size-3.5" /> {t.title}
                </>
              ),
            };
          })}
        />
      </div>

      {tab === "keys" && (
        <div className="flex flex-col gap-4">
          <Card>
            <CardHeader
              title="Home-network keys"
              description="One card per key: its profile, status and public key in every format. New SIMs should carry the newest active key."
              actions={
                writable &&
                s.has_plan && (
                  <>
                    <Button size="sm" variant="outline" onClick={() => setDialog({ kind: "import" })}>
                      <Upload className="size-3.5" /> Import key
                    </Button>
                    <Button size="sm" variant="primary" onClick={() => setDialog({ kind: "generate" })} disabled={s.next_id === 0}>
                      <Plus className="size-3.5" /> Generate key
                    </Button>
                  </>
                )
              }
            />
            {s.sim_key && (
              <p className="border-b border-line px-4 py-2 text-xs text-fg-muted">
                <ShieldCheck className="mr-1.5 inline size-3.5 align-[-3px] text-ok" />New SIMs: key <b className="font-mono text-fg">{s.sim_key.id}</b>, protection scheme{" "}
                <b className="font-mono text-fg">{s.sim_key.scheme}</b> ({PROFILES[s.sim_key.scheme]?.name}), the newest key the deployed UDM loads.
              </p>
            )}
            <div className="flex flex-col gap-3 p-4">
              {keys.map((k) => (
                <KeyCard
                  key={k.id}
                  k={k}
                  keys={keys}
                  has5G={s.has_5g}
                  writable={writable}
                  busy={busy}
                  onRetire={() => setDialog({ kind: "retire", id: k.id })}
                  onReinstate={() => act.mutate({ kind: "reinstate", id: k.id })}
                  onDelete={() => setDialog({ kind: "delete", id: k.id })}
                  onLabel={() => setDialog({ kind: "label", id: k.id })}
                  onSimData={() => {
                    setSimKey(k.id);
                    setTab("sim");
                  }}
                />
              ))}
              {keys.length === 0 && <p className="text-sm text-fg-muted">No keys.</p>}
            </div>
          </Card>

          <Card>
            <CardHeader
              title="What the UDM loads now"
              description="The hnet list of the running /etc/open5gs/udm.yaml and the key files it names, checked on this host (only public keys are shown)."
              actions={<Badge tone={live.tone}>{live.text}</Badge>}
            />
            {s.live.error && <ErrorBox error={new Error(s.live.error)} className="m-4" />}
            {s.live.keys.length > 0 ? (
              <Table>
                <thead>
                  <tr>
                    <Th>Key ID</Th>
                    <Th>Scheme</Th>
                    <Th>File</Th>
                    <Th>State</Th>
                  </tr>
                </thead>
                <tbody>
                  {s.live.keys.map((k) => (
                    <tr key={`${k.id}-${k.path}`}>
                      <Td className="font-mono tabular-nums">{k.id}</Td>
                      <Td>{PROFILES[k.scheme]?.name ?? k.scheme}</Td>
                      <Td className="font-mono text-[12px] break-all">{k.path}</Td>
                      <Td>
                        {!k.loads ? (
                          <Badge tone="err">missing or invalid</Badge>
                        ) : k.published ? (
                          <Badge tone="err">{k.published}</Badge>
                        ) : k.planned ? (
                          <Badge tone="ok">loaded, in the plan</Badge>
                        ) : (
                          <Badge tone="warn">loaded, not in the plan</Badge>
                        )}
                      </Td>
                    </tr>
                  ))}
                </tbody>
              </Table>
            ) : (
              <p className="px-4 py-3 text-sm text-fg-muted">
                {s.deployed ? "The UDM configuration lists no key: SIMs that conceal their identity can't register on 5G." : "Nothing deployed yet."}
              </p>
            )}
          </Card>

          <Card>
            <CardHeader title="How SUCI concealment works" description="Every term on this page." />
            <dl className="grid gap-x-6 gap-y-3 p-4 md:grid-cols-2">
              {explain.map((e) => (
                <div key={e.term}>
                  <dt className="text-xs font-semibold text-fg">{e.term}</dt>
                  <dd className="mt-0.5 text-xs text-fg-muted">{e.text}</dd>
                </div>
              ))}
            </dl>
          </Card>
        </div>
      )}

      {tab === "sim" && <SimProgramming keys={keys} keyId={simKey} onKeyId={setSimKey} />}

      {tab === "review" && (
        <ReviewStep
          canDeploy={canDeploy && errors.length === 0}
          deploying={deploy.isPending}
          onDeploy={(ack) => deploy.mutate(ack)}
          error={deploy.error}
          goStep={() => setTab("keys")}
          deployed={s.deployed}
        />
      )}
      {tab === "deploy" && <DeployStep jobId={jobId} onBack={() => setTab("review")} />}

      <PageActionBar>
        {s.deployed ? <Badge tone="ok">deployed</Badge> : <Badge>not deployed</Badge>}
        {!writable && <Badge>read-only</Badge>}
        {s.draft_differs && (
          <Badge tone="warn">
            <Dot tone="warn" /> undeployed key changes
          </Badge>
        )}
        {writable && s.draft_differs && s.deployed && (
          <Button variant="ghost" size="sm" onClick={() => act.mutate({ kind: "discard" })} disabled={busy}>
            <Undo2 className="size-3.5" /> Discard
          </Button>
        )}
        {canDeploy && s.has_plan && (
          <Button variant="primary" size="sm" disabled={deploy.isPending || tab === "review"} onClick={() => setTab("review")}>
            <Play className="size-3.5" /> Review & deploy
          </Button>
        )}
      </PageActionBar>

      <GenerateDialog
        open={dialog?.kind === "generate"}
        onOpenChange={(v) => !v && setDialog(undefined)}
        next={s.next_id}
        taken={taken}
        busy={generate.isPending}
        error={<ErrorBox error={generate.error} />}
        onGenerate={(b) => generate.mutate(b)}
      />
      <ImportDialog
        open={dialog?.kind === "import"}
        onOpenChange={(v) => !v && setDialog(undefined)}
        next={s.next_id}
        taken={taken}
        busy={imp.isPending}
        error={<ErrorBox error={imp.error} />}
        onImport={(b) => imp.mutate(b)}
      />
      {sel && (
        <>
          <LabelDialog
            open={dialog?.kind === "label"}
            onOpenChange={(v) => !v && setDialog(undefined)}
            id={sel.id}
            current={sel.label ?? ""}
            busy={act.isPending}
            onSave={(label) => act.mutate({ kind: "label", id: sel.id, label })}
          />
          <RetireConfirm
            open={dialog?.kind === "retire"}
            onOpenChange={(v) => !v && setDialog(undefined)}
            id={sel.id}
            busy={act.isPending}
            onConfirm={() => act.mutate({ kind: "retire", id: sel.id })}
          />
          <DeleteConfirm
            open={dialog?.kind === "delete"}
            onOpenChange={(v) => !v && setDialog(undefined)}
            id={sel.id}
            busy={act.isPending}
            onConfirm={() => act.mutate({ kind: "delete", id: sel.id })}
          />
        </>
      )}
    </Page>
  );
}
