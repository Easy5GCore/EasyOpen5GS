// The link's policy and allowed sources (PUT /link/settings?kind=), edited
// by the core's administrator after pairing. The EasyDNS link has allowed
// sources only: it applies nothing, so it has no policy.
import { useState } from "react";
import { useMutation, useQueryClient } from "@tanstack/react-query";
import { toast } from "sonner";
import { Save } from "lucide-react";
import { api, unwrap, type Schemas } from "@/lib/api";
import { autoApplyOptions, parseSources, peerKinds } from "@/lib/link";
import {
  Button,
  Dialog,
  ErrorBox,
  Field,
  Switch,
  Textarea,
} from "@/components/ui";

export function LinkSettingsDialog({
  open,
  onOpenChange,
  view,
}: {
  open: boolean;
  onOpenChange: (v: boolean) => void;
  view: Schemas["LinkView"];
}) {
  const qc = useQueryClient();
  const kind = view.peer_kind;
  const ims = kind === "easyims";
  const name = peerKinds[kind].title;
  const [policy, setPolicy] = useState(view.policy);
  const [sources, setSources] = useState(view.allowed_sources.join("\n"));
  const parsed = parseSources(sources);
  const save = useMutation({
    mutationFn: () =>
      unwrap(
        api.PUT("/link/settings", {
          params: { query: { kind } },
          body: ims
            ? { policy, allowed_sources: parsed.sources }
            : { allowed_sources: parsed.sources },
        }),
      ),
    onSuccess: () => {
      toast.success("Link settings saved");
      void qc.invalidateQueries({ queryKey: ["link"] });
      onOpenChange(false);
    },
  });
  return (
    <Dialog
      open={open}
      onOpenChange={onOpenChange}
      wide
      title="Link settings"
      description={
        ims
          ? "What EasyIMS may apply on its own, and where its link token works from. Takes effect at once; nothing is deployed."
          : "Where EasyDNS's link token works from. Takes effect at once; nothing is deployed."
      }
      footer={
        <>
          <Button variant="ghost" onClick={() => onOpenChange(false)}>
            Cancel
          </Button>
          <Button
            variant="primary"
            onClick={() => save.mutate()}
            loading={save.isPending}
            disabled={parsed.bad.length > 0 || parsed.sources.length === 0}
          >
            <Save className="size-3.5" /> Save
          </Button>
        </>
      }
    >
      <div className="space-y-4">
        {ims && (
          <>
            <div>
              <h4 className="label-caps mb-1">Applied without a person</h4>
              <div className="grid gap-1.5 md:grid-cols-3">
                {autoApplyOptions.map((o) => (
                  <label
                    key={o.value}
                    className="flex cursor-pointer items-start gap-2 rounded-md border border-line px-3 py-2 hover:bg-surface-2"
                  >
                    <input
                      type="radio"
                      name="settings-auto-apply"
                      className="mt-0.5"
                      checked={policy.auto_apply === o.value}
                      onChange={() =>
                        setPolicy({ ...policy, auto_apply: o.value })
                      }
                    />
                    <span>
                      <span className="text-[13px] font-medium">{o.title}</span>
                      <span className="block text-[12px] text-fg-muted">
                        {o.explain}
                      </span>
                    </span>
                  </label>
                ))}
              </div>
            </div>
            <label className="flex items-start gap-2.5">
              <Switch
                checked={policy.require_core_approval}
                onCheckedChange={(v) =>
                  setPolicy({ ...policy, require_core_approval: v })
                }
                label="Ask me first"
              />
              <span>
                <span className="text-[13px] font-medium">Ask me first</span>
                <span className="block text-[12px] text-fg-muted">
                  Hold every change EasyIMS applies as "waits for you" until a
                  core administrator approves it on this page.
                </span>
              </span>
            </label>
            <label className="flex items-start gap-2.5">
              <Switch
                checked={policy.share_metrics}
                onCheckedChange={(v) =>
                  setPolicy({ ...policy, share_metrics: v })
                }
                label="Share metrics"
              />
              <span>
                <span className="text-[13px] font-medium">Share metrics</span>
                <span className="block text-[12px] text-fg-muted">
                  Honour EasyIMS's request to scrape the NF metrics (MME, AMF,
                  SMF, UPF, PCF). Off: never shared. Turning it off changes the
                  metrics addresses on EasyIMS's next plan (disruptive).
                </span>
              </span>
            </label>
          </>
        )}
        <Field
          label="Where the link token works from"
          hint={`One address or CIDR per line (a bare IPv4 address means that address only, /32). Pairing set it to the address ${name} paired from; add ${name}'s second management address if it has one. Calls from anywhere else get 401 link.source_not_allowed.`}
          error={
            parsed.bad.length
              ? `Not an address or CIDR: ${parsed.bad.join(", ")}`
              : parsed.sources.length === 0
                ? "Give at least one"
                : undefined
          }
        >
          <Textarea
            rows={3}
            className="mono"
            value={sources}
            onChange={(e) => setSources(e.target.value)}
          />
        </Field>
        <ErrorBox error={save.error} />
      </div>
    </Dialog>
  );
}
