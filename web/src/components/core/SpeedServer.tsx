// The Server tab of the Speed tests page: the built-in speed test server's
// settings. They are the core plan's speed test fields (the same ones as the
// Speed test card in Core setup, Data networks): this tab edits the core
// draft, saves it, then Review & deploy applies it. Only the speed test
// service and its firewall rule change; the Open5GS functions are not touched.
import { useState } from "react";
import { toast } from "sonner";
import { Gauge, Play, Save, Undo2 } from "lucide-react";
import type { CoreProblem as Problem, CoreSite, CoreSpeedTest as SpeedTest } from "@/lib/api";
import { changedParams, effective, gatewayOf, speedTestNetworks, speedTestOf, speedTestURLs, SPEED_DEFAULTS } from "@/lib/speedserver";
import { Badge, Button, Callout, Card, CardHeader, Confirm, Dot, ErrorBox, Field, Input, PageActionBar, Spinner, Switch } from "@/components/ui";
import { fieldError, fieldWarning, NumberInput } from "@/components/core/parts";
import { DeployStep, draftProblemsTitle, ProblemList, ReviewStep } from "@/components/core/CoreDeploy";
import { useCoreDraft } from "@/components/core/useCoreDraft";

type Stage = "edit" | "review" | "deploy";

export function SpeedServerTab() {
  const c = useCoreDraft();
  const [stage, setStageState] = useState<Stage>("edit");
  const [toReview, setToReview] = useState(false);
  const setStage = setStageState;
  if (!c.work || !c.st.data) {
    return (
      <>
        <ErrorBox error={c.st.error} />
        {!c.st.error && <Spinner />}
      </>
    );
  }
  const site = c.work;
  const state = c.st.data;
  const st = speedTestOf(site);
  const problems = state.problems ?? [];
  const mine = problems.filter((p) => p.field.startsWith("speedtest"));
  const setSt = (fn: (x: SpeedTest) => void) =>
    c.set((s) => {
      const x = speedTestOf(s);
      fn(x);
      s.speedtest = x;
    });
  const review = async () => {
    setToReview(true);
    const ok = await c.saveNow();
    setToReview(false);
    if (ok) setStage("review");
  };

  return (
    <>
      <ErrorBox error={c.save.error} className="mb-4" />
      {mine.length > 0 && stage === "edit" && (
        <Callout tone={mine.some((p) => p.severity === "error") ? "warn" : "info"} title={draftProblemsTitle(mine)} className="mb-4">
          <ProblemList problems={mine} goStep={() => undefined} />
        </Callout>
      )}
      {stage === "edit" && (
        <fieldset disabled={!c.writable} className="min-w-0 space-y-4">
          <ServerCard site={site} st={st} setSt={setSt} problems={problems} />
          <ParametersCard st={st} setSt={setSt} problems={problems} />
        </fieldset>
      )}
      {stage === "review" && (
        <>
          <Callout tone="info" title="What applying does" className="mb-4">
            Deploying writes the speed test service's unit file and the firewall rule for its port, then restarts <span className="mono">easyopen5gs-speedtest.service</span> only.
            No Open5GS function restarts and phones stay attached; a speed test running on a phone at that moment is cut short. If the draft also holds changes elsewhere in the core plan, the
            list below shows them: they are deployed too. A file you edited by hand is merged or asked about, never silently overwritten.
          </Callout>
          <ReviewStep
            canDeploy={c.writable && c.missing.length === 0}
            deploying={c.deploy.isPending}
            onDeploy={(ack, overwrite) => c.deploy.mutate({ ack, overwrite }, { onSuccess: () => setStage("deploy") })}
            error={c.deploy.error}
            goStep={() => setStage("edit")}
            deployed={state.deployed}
          />
        </>
      )}
      {stage === "deploy" && <DeployStep jobId={c.jobId} onBack={() => setStage("edit")} />}

      <PageActionBar>
        {state.deployed ? <Badge tone="ok">deployed</Badge> : <Badge>not deployed</Badge>}
        {!c.writable && <Badge>read-only</Badge>}
        {c.dirty && (
          <Badge tone="warn">
            <Dot tone="warn" /> unsaved changes
          </Badge>
        )}
        {stage !== "edit" && (
          <Button variant="ghost" size="sm" onClick={() => setStage("edit")}>
            Back to settings
          </Button>
        )}
        {c.writable && c.dirty && (
          <Button variant="ghost" size="sm" onClick={c.discard} disabled={c.save.isPending}>
            <Undo2 className="size-3.5" /> Discard
          </Button>
        )}
        {c.writable && (
          <Button
            variant="outline"
            size="sm"
            disabled={!c.unsaved}
            loading={c.save.isPending && !toReview}
            onClick={() => c.save.mutate(c.work!, { onSuccess: () => toast.success("Draft saved. Deploy to make it live.") })}
          >
            <Save className="size-3.5" /> Save draft
          </Button>
        )}
        {c.writable && (
          <Button variant="primary" size="sm" disabled={c.deploy.isPending || stage === "review"} loading={toReview} onClick={() => void review()}>
            <Play className="size-3.5" /> Review & deploy
          </Button>
        )}
      </PageActionBar>
      <Confirm
        open={c.blocker.status === "blocked"}
        onOpenChange={(v) => !v && c.blocker.reset?.()}
        title="Leave without saving?"
        confirmLabel="Discard changes"
        danger
        onConfirm={() => c.blocker.proceed?.()}
      >
        Your speed test server changes are not saved and will be lost.
      </Confirm>
    </>
  );
}

type SetSt = (fn: (x: SpeedTest) => void) => void;
type Problems = Problem[] | null | undefined;

function ServerCard({ site, st, setSt, problems }: { site: CoreSite; st: SpeedTest; setSt: SetSt; problems: Problems }) {
  const err = (f: string) => fieldError(problems, f);
  const warn = (f: string) => fieldWarning(problems, f);
  const named = st.dnns ?? [];
  const serving = speedTestNetworks(site, st);
  const urls = speedTestURLs(site, st);
  const port = effective(st, "port");
  return (
    <Card>
      <CardHeader
        title={
          <span className="flex items-center gap-2">
            <Gauge className="size-4 text-accent" />
            Speed test server
            {!st.disabled && <Badge tone="info">on</Badge>}
          </span>
        }
        description="The LibreSpeed page the core serves to its own phones. These are the same settings as the Speed test card in Core setup, Data networks: change either place and the other shows it."
      />
      <div className="grid gap-4 p-4 sm:grid-cols-2">
        <Field
          label="Enabled"
          hint="On by default. On: the core runs the speed-test service and the firewall opens its port to the UE pools only, never to the management network. Off: the service is stopped and removed at the next deployment (saved results stay)."
        >
          <div className="flex h-8.5 items-center">
            <Switch checked={!st.disabled} label="Speed test server enabled" onCheckedChange={(v) => setSt((x) => void (x.disabled = !v))} />
          </div>
        </Field>
        <Field
          label="Port"
          hint={warn("speedtest.port") ?? "TCP port, 1-65535; 0 or empty: 80, so phones need type no port. Reachable from the UE pools only. Another port must be typed on the phone (http://10.45.0.1:8080)."}
          error={err("speedtest.port")}
        >
          <NumberInput value={st.port} min={0} max={65535} onChange={(v) => setSt((x) => void (x.port = v))} />
        </Field>
        <div className="sm:col-span-2">
          <Field
            label="Serve on these data networks"
            hint={
              warn("speedtest.dnns") ??
              "Which data networks' gateway addresses serve the page. None selected: the first data network that is not for IMS or XCAP (the internet one). A phone reaches only the gateway of the network its own session is on, so select every network you want to test over."
            }
            error={err("speedtest.dnns") ?? problems?.find((p) => p.field.startsWith("speedtest.dnns[") && p.severity === "error")?.message}
          >
            <div className="flex flex-wrap gap-x-6 gap-y-2">
              {site.dnns.map((d) => (
                <div key={d.name} className="flex items-center gap-2 text-sm">
                  <Switch
                    checked={named.some((n) => n.toLowerCase() === d.name.toLowerCase())}
                    label={`Serve on ${d.name}`}
                    onCheckedChange={(v) =>
                      setSt((x) => {
                        const rest = (x.dnns ?? []).filter((n) => n.toLowerCase() !== d.name.toLowerCase());
                        x.dnns = v ? [...rest, d.name] : rest;
                      })
                    }
                  />
                  <span>{d.name}</span>
                </div>
              ))}
            </div>
          </Field>
        </div>
        <div className="sm:col-span-2">
          <Field
            label="Listen address per data network"
            hint="Always the data network's gateway: the first address of its UE pool, which the UPF's ogstun interface carries. It cannot be changed here. Another address inside a pool would be handed out to a phone by the SMF as an ordinary UE address, and adding one to ogstun means changing the interface the UPF and every UE pool depend on, so the core never does it for a speed test."
          >
            <div className="mono flex flex-col gap-0.5 text-sm">
              {serving.length === 0 ? (
                <span className="text-fg-subtle">no data network serves the page</span>
              ) : (
                serving.map((d) => (
                  <span key={d.name}>
                    {d.name}: {gatewayOf(d)}:{port} <span className="text-fg-subtle">({d.subnet})</span>
                  </span>
                ))
              )}
            </div>
          </Field>
        </div>
        <div className="sm:col-span-2">
          <Field
            label="Address phones open"
            hint="Read-only. Type this in the phone's browser (plain http, no certificate). The phone needs a session on that data network to reach it."
          >
            <div className="mono flex min-h-8.5 flex-col justify-center text-sm">
              {!st.disabled && urls.length > 0 ? (
                urls.map((u) => (
                  <span key={u.dnn}>
                    {u.url} <span className="text-fg-subtle">({u.dnn})</span>
                  </span>
                ))
              ) : (
                <span className="text-fg-subtle">{st.disabled ? "off" : "no address"}</span>
              )}
            </div>
          </Field>
        </div>
      </div>
    </Card>
  );
}

function ParametersCard({ st, setSt, problems }: { st: SpeedTest; setSt: SetSt; problems: Problems }) {
  const err = (f: string) => fieldError(problems, f);
  const changed = changedParams(st);
  const num = (
    key: "download_seconds" | "upload_seconds" | "download_streams" | "upload_streams" | "ping_count" | "chunk_mib",
    label: string,
    max: number,
    hint: string,
  ) => (
    <Field label={label} hint={`${hint} Default ${SPEED_DEFAULTS[key]}; 1-${max}.`} error={err(`speedtest.${key}`)}>
      <NumberInput value={effective(st, key)} min={1} max={max} invalid={!!err(`speedtest.${key}`)} onChange={(v) => setSt((x) => void (x[key] = v))} />
    </Field>
  );
  return (
    <Card>
      <CardHeader
        title="Test parameters"
        description="Server-side defaults the page starts with, so every phone runs the same test. A value equal to LibreSpeed's default is not sent. Deploying restarts the speed-test service only."
      />
      <div className="grid gap-4 p-4 sm:grid-cols-3">
        {num("download_seconds", "Download duration (s)", 300, "Longest the download phase runs (time_dl_max). The test may end sooner on a fast path.")}
        {num("upload_seconds", "Upload duration (s)", 300, "Longest the upload phase runs (time_ul_max).")}
        {num("ping_count", "Ping count", 100, "Ping requests the latency and jitter are taken from (count_ping).")}
        {num("download_streams", "Download streams", 32, "Parallel download connections (xhr_dlMultistream). More fills a fast path but needs more phone memory.")}
        {num("upload_streams", "Upload streams", 32, "Parallel upload connections (xhr_ulMultistream).")}
        {num("chunk_mib", "Chunk size (MiB)", 1024, "Size of each download request (garbagePhp_chunkSize); the phone stops one when the phase time is up.")}
        <Field
          label="Overhead compensation"
          hint={`Factor the measured speed is multiplied by for TCP, IP and GTP-U headers (overheadCompensationFactor). Default ${SPEED_DEFAULTS.overhead_compensation}; 1-2. 1 shows the raw payload rate.`}
          error={err("speedtest.overhead_compensation")}
        >
          <Input
            type="number"
            inputMode="decimal"
            step="0.01"
            min={1}
            max={2}
            value={effective(st, "overhead_compensation")}
            aria-invalid={!!err("speedtest.overhead_compensation") || undefined}
            onChange={(e) => {
              const n = parseFloat(e.target.value);
              setSt((x) => void (x.overhead_compensation = Number.isFinite(n) ? n : 0));
            }}
          />
        </Field>
        <Field
          label="Log results"
          hint="On (default): every finished test is saved on the Results tab with the UE that ran it. Off: the page does not post results and the service refuses any it gets; tests already saved stay."
        >
          <div className="flex h-8.5 items-center">
            <Switch checked={!st.log_disabled} label="Log results" onCheckedChange={(v) => setSt((x) => void (x.log_disabled = !v))} />
          </div>
        </Field>
        <div className="sm:col-span-3 text-xs text-fg-subtle">
          {changed.length ? (
            <>
              Sent to the service: <span className="mono">{changed.join(" ")}</span>
            </>
          ) : (
            "All parameters are at LibreSpeed's defaults: nothing is sent and the page is unchanged."
          )}
        </div>
      </div>
    </Card>
  );
}
