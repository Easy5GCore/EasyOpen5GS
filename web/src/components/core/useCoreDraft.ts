// The core plan's draft as a page edits it, shared by pages that edit one
// part of it (Data networks, IMS & voice) the way Core setup edits all of
// it: load GET /core/site, edit a working copy, save it with PUT /core/site,
// review (POST /core/preview, in ReviewStep) and deploy (POST /core/deploy).
import { useEffect, useMemo, useState } from "react";
import { useBlocker } from "@tanstack/react-router";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { api, unwrap, type CoreSite as Site, type CoreState } from "@/lib/api";
import { useCan } from "@/lib/auth";
import { canon, strip, toBody, withRanBindings } from "@/lib/core";

export function useCoreDraft() {
  const can = useCan();
  const writable = can("config.write");
  const qc = useQueryClient();
  const st = useQuery({ queryKey: ["core-site"], queryFn: () => unwrap(api.GET("/core/site")) });
  const host = useQuery({ queryKey: ["core-host"], queryFn: () => unwrap(api.GET("/core/host")) });
  const facts = host.data?.facts;
  const [work, setWork] = useState<Site>();
  const [base, setBase] = useState<string>();
  const [saved, setSaved] = useState<string>();
  const [jobId, setJobId] = useState<number>();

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
  const dirty = useMemo(() => !!work && base !== undefined && current !== base, [work, base, current]);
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
      unwrap(api.POST("/core/deploy", { body: { acknowledge_risks: ack, overwrite } })),
    onSuccess: (r) => {
      setJobId(r.job_id);
      void qc.invalidateQueries({ queryKey: ["core-site"] });
      void qc.invalidateQueries({ queryKey: ["core-status"] });
      void qc.invalidateQueries({ queryKey: ["core-ims"] });
    },
  });
  const blocker = useBlocker({
    shouldBlockFn: () => dirty,
    enableBeforeUnload: () => dirty,
    disabled: !dirty,
    withResolver: true,
  });

  const set = (fn: (s: Site) => void) =>
    setWork((cur) => {
      const n = structuredClone(cur!);
      fn(n);
      return n;
    });

  /** saveNow stores the draft when it differs; false when saving failed. */
  const saveNow = async () => {
    if (!unsaved || !writable || !work) return true;
    try {
      await save.mutateAsync(work);
      return true;
    } catch {
      return false;
    }
  };
  const discard = () => st.data && load(st.data);
  const missing = (host.data?.prerequisites ?? []).filter((p) => !p.ok);

  return { st, host, facts, work, set, dirty, unsaved, save, saveNow, deploy, jobId, blocker, writable, discard, missing }
}
