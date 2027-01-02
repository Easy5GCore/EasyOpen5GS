import { useEffect, useMemo, useState } from "react";
import { useBlocker } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import {
  ChevronLeft,
  ChevronRight,
  FileDiff,
  Globe,
  Network,
  Play,
  RadioTower,
  Save,
  Undo2,
  Phone,
} from "lucide-react";
import { useCan } from "@/lib/auth";
import { cn, fmtRelative } from "@/lib/utils";
import { api, unwrap, type CoreSite as Site, type CoreState } from "@/lib/api";
import {
  canon,
  strip,
  toBody,
  withRanBindings,
  WIZARD_STEPS,
  type WizardStep,
} from "@/lib/core";
import { Page } from "@/components/layout/AppShell";
import {
  Badge,
  Button,
  Callout,
  Confirm,
  Dot,
  ErrorBox,
  PageActionBar,
  PageHeader,
  Segmented,
  Spinner,
} from "@/components/ui";
import { HistoryButton } from "@/components/history/SettingsHistory";
import { CoreStep, DnnStep, NetworkingStep } from "@/components/core/steps";
import { ImsStep } from "@/components/core/ImsStep";
import { NetworkTimeZoneCard } from "@/components/chrony/NetworkZone";
import {
  DeployStep,
  ProblemList,
  draftProblemsTitle,
  ReviewStep,
} from "@/components/core/CoreDeploy";

const steps: { key: WizardStep; title: string; icon: typeof RadioTower }[] = [
  { key: "core", title: "Core", icon: RadioTower },
  { key: "networking", title: "Networking", icon: Network },
  { key: "dnns", title: "Data networks", icon: Globe },
  { key: "ims", title: "EasyIMS", icon: Phone },
  { key: "review", title: "Review", icon: FileDiff },
  { key: "deploy", title: "Deploy", icon: Play },
];

export function CoreSetupPage() {
  const can = useCan();
  const writable = can("config.write");
  const qc = useQueryClient();
  const st = useQuery({
    queryKey: ["core-site"],
    queryFn: () => unwrap(api.GET("/core/site")),
  });
  const host = useQuery({
    queryKey: ["core-host"],
    queryFn: () => unwrap(api.GET("/core/host")),
  });
  const facts = host.data?.facts;

  const [work, setWork] = useState<Site>();
  // base: the loaded draft as the page first shows it (with the RAN
  // bindings filled in), for "unsaved changes"; saved: the draft as stored,
  // so Review saves those fill-ins too.
  const [base, setBase] = useState<string>();
  const [saved, setSaved] = useState<string>();
  const [step, setStep] = useState<WizardStep>("core");
  const [jobId, setJobId] = useState<number>();
  const [toReview, setToReview] = useState(false);

  const load = (c: CoreState) => {
    const raw = strip(c.site ?? c.defaults);
    const w = withRanBindings(raw, facts);
    setWork(w);
    setBase(canon(w));
    setSaved(canon(raw));
  };
  const ready = !!st.data && (!!host.data || !!host.error);
  useEffect(() => {
    if (ready && !work) load(st.data!);
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [ready, work]);

  const current = work ? canon(work) : "";
  const dirty = useMemo(
    () => !!work && base !== undefined && current !== base,
    [work, base, current],
  );
  const unsaved = !!work && saved !== undefined && current !== saved;

  const save = useMutation({
    mutationFn: (s: Site) => unwrap(api.PUT("/core/site", { body: toBody(s) })),
    onSuccess: (d) => {
      qc.setQueryData(["core-site"], d);
      void qc.invalidateQueries({ queryKey: ["core-ims"] });
      load(d);
    },
  });
  const deploy = useMutation({
    mutationFn: ({ ack, overwrite }: { ack: string[]; overwrite: string[] }) =>
      unwrap(
        api.POST("/core/deploy", {
          body: { acknowledge_risks: ack, overwrite },
        }),
      ),
    onSuccess: (r) => {
      setJobId(r.job_id);
      setStep("deploy");
      void qc.invalidateQueries({ queryKey: ["core-site"] });
      void qc.invalidateQueries({ queryKey: ["core-status"] });
    },
  });
  const blocker = useBlocker({
    shouldBlockFn: () => dirty,
    enableBeforeUnload: () => dirty,
    disabled: !dirty,
    withResolver: true,
  });

  if (!work || !st.data) {
    return (
      <Page>
        <ErrorBox error={st.error} />
        {!st.error && <Spinner />}
      </Page>
    );
  }
  const state = st.data;
  const deployed = state.deployed;
  const set = (fn: (s: Site) => void) =>
    setWork((cur) => {
      const n = structuredClone(cur!);
      fn(n);
      return n;
    });

  /** saveNow stores the draft when it differs; false when saving failed. */
  const saveNow = async () => {
    if (!unsaved || !writable) return true;
    try {
      await save.mutateAsync(work);
      return true;
    } catch {
      return false;
    }
  };
  /** review saves first: the preview and the deployment use the saved draft. */
  const review = async () => {
    setToReview(true);
    const ok = await saveNow();
    setToReview(false);
    if (ok) setStep("review");
  };
  const go = (s: WizardStep) => (s === "review" ? void review() : setStep(s));
  const idx = WIZARD_STEPS.indexOf(step);
  const problems = state.problems ?? [];
  const missing = (host.data?.prerequisites ?? []).filter((p) => !p.ok);
  const stepProps = { site: work, set, problems, facts, writable };

  return (
    <Page>
      <PageHeader
        icon={<RadioTower className="size-4.5" />}
        title={deployed ? "Core settings" : "Core setup"}
        description={
          deployed
            ? `The Open5GS core in force${state.deployed_at ? `, deployed ${fmtRelative(state.deployed_at)}` : ""}. Change anything, review what it does, then deploy again.`
            : "Set up the Open5GS 4G/5G core in four steps. The defaults give a working core on this host's own address: you can go straight through and deploy."
        }
        actions={<HistoryButton kind="core" />}
      />
      <ErrorBox error={save.error} className="mb-4" />
      <ErrorBox error={host.error} className="mb-4" />
      {missing.length > 0 && (
        <Callout
          tone="warn"
          title="Software missing on this host"
          className="mb-4"
        >
          <ul className="list-disc pl-5">
            {missing.map((m) => (
              <li key={m.name}>
                {m.name}: {m.detail}
              </li>
            ))}
          </ul>
        </Callout>
      )}
      {problems.length > 0 && step !== "review" && step !== "deploy" && (
        <Callout
          tone={problems.some((p) => p.severity === "error") ? "warn" : "info"}
          title={draftProblemsTitle(problems)}
          className="mb-4"
        >
          <ProblemList problems={problems} goStep={go} />
          <p className="mt-1.5 text-xs text-fg-muted">
            {problems.some((p) => p.severity === "error")
              ? "Deployment refuses a draft with errors."
              : "Warnings don't stop a deployment."}
            {dirty &&
              " These are the saved settings: save to check your changes."}
          </p>
        </Callout>
      )}

      <div className="mb-4 flex justify-center">
        <Segmented<WizardStep>
          value={step}
          onChange={go}
          options={steps.map((s, i) => {
            const Icon = s.icon;
            return {
              value: s.key,
              disabled:
                (s.key === "deploy" && !jobId) ||
                (deploy.isPending && s.key !== step) ||
                (s.key === "review" && (save.isPending || !writable)),
              label: (
                <>
                  <span
                    className={cn(
                      "grid size-4 place-items-center rounded-full border text-[10px]",
                      step === s.key
                        ? "border-accent text-accent"
                        : "border-line-strong",
                    )}
                  >
                    {i + 1}
                  </span>
                  <Icon className="size-3.5" /> {s.title}
                </>
              ),
            };
          })}
        />
      </div>

      <fieldset disabled={!writable} className="min-w-0">
        {step === "core" && <CoreStep {...stepProps} />}
        {step === "core" && <NetworkTimeZoneCard coreDeployed={st.data?.applied != null} />}
        {step === "networking" && <NetworkingStep {...stepProps} />}
        {step === "dnns" && <DnnStep {...stepProps} />}
        {step === "ims" && <ImsStep {...stepProps} />}
      </fieldset>
      {step === "review" && (
        <ReviewStep
          canDeploy={writable && missing.length === 0}
          deploying={deploy.isPending}
          onDeploy={(ack, overwrite) => deploy.mutate({ ack, overwrite })}
          error={deploy.error}
          goStep={go}
          deployed={deployed}
          site={stepProps.site}
        />
      )}
      {step === "deploy" && (
        <DeployStep jobId={jobId} onBack={() => void review()} />
      )}

      {idx < 4 && (
        <div className="mt-4 flex justify-between">
          <Button
            variant="ghost"
            disabled={idx === 0}
            onClick={() => setStep(WIZARD_STEPS[idx - 1])}
          >
            <ChevronLeft className="size-4" /> Back
          </Button>
          <Button
            variant="primary"
            loading={idx === 3 && toReview}
            disabled={idx === 3 && !writable}
            onClick={() => go(WIZARD_STEPS[idx + 1])}
          >
            {idx === 3 ? "Review" : "Next"} <ChevronRight className="size-4" />
          </Button>
        </div>
      )}

      <PageActionBar>
        {deployed ? (
          <Badge tone="ok">deployed</Badge>
        ) : (
          <Badge>not deployed</Badge>
        )}
        {!writable && <Badge>read-only</Badge>}
        {dirty && (
          <Badge tone="warn">
            <Dot tone="warn" /> unsaved changes
          </Badge>
        )}
        {writable && dirty && (
          <Button
            variant="ghost"
            size="sm"
            onClick={() => load(state)}
            disabled={save.isPending}
          >
            <Undo2 className="size-3.5" /> Discard
          </Button>
        )}
        {writable && (
          <Button
            variant="outline"
            size="sm"
            disabled={!unsaved}
            loading={save.isPending && !toReview}
            onClick={() =>
              save.mutate(work, {
                onSuccess: () =>
                  toast.success("Draft saved. Deploy to make it live."),
              })
            }
          >
            <Save className="size-3.5" /> Save draft
          </Button>
        )}
        {writable && (
          <Button
            variant="primary"
            size="sm"
            disabled={deploy.isPending || step === "review"}
            loading={toReview}
            onClick={() => void review()}
          >
            <Play className="size-3.5" /> Review & deploy
          </Button>
        )}
      </PageActionBar>
      <Confirm
        open={blocker.status === "blocked"}
        onOpenChange={(v) => !v && blocker.reset?.()}
        title="Leave without saving?"
        confirmLabel="Discard changes"
        danger
        onConfirm={() => blocker.proceed?.()}
      >
        Your core settings are not saved and will be lost.
      </Confirm>
    </Page>
  );
}
