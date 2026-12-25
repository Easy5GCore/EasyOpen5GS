import { useEffect, useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link } from '@tanstack/react-router'
import { toast } from 'sonner'
import { AlertTriangle, CheckCircle2, FileDiff, ShieldAlert, XCircle } from 'lucide-react'
import { api, errorMessage, unwrap, type ComponentInfo } from '@/lib/api'
import { cn } from '@/lib/utils'
import { Badge, Button, Callout, Dialog, ErrorBox, Input, Spinner } from '@/components/ui'
import { DiffViewer } from '@/components/monaco/editors'
import { SideNav, SideNavLabel } from '@/components/layout/SidePanel'
import { JobSteps, JobSummary, useJob } from './JobProgress'

import { MERGED_NOTE } from '@/lib/staledraft'

export function ReviewDialog({ component, open, onOpenChange, onJump, onHistory }: { component: ComponentInfo; open: boolean; onOpenChange: (v: boolean) => void; onJump?: (path: string, line: number) => void; onHistory?: () => void }) {
  const qc = useQueryClient()
  const [sel, setSel] = useState(0)
  const [reason, setReason] = useState('')
  // answers[path][i]: the answer to conflict i of a file (live = keep the hand-edited line).
  const [answers, setAnswers] = useState<Record<string, string[]>>({})
  const [jobId, setJobId] = useState<number>()

  const review = useQuery({
    queryKey: ['review', component.name, JSON.stringify(answers)],
    queryFn: () =>
      unwrap(
        api.POST('/config/components/{component}/review/resolved', {
          params: { path: { component: component.name } },
          body: { resolutions: answers },
        }),
      ),
    placeholderData: (prev) => prev,
    enabled: open && !jobId,
    gcTime: 0,
    staleTime: 0,
  })

  useEffect(() => {
    if (open) {
      setSel(0)
      setReason('')
      setAnswers({})
      setJobId(undefined)
    }
  }, [open])

  const apply = useMutation({
    mutationFn: () =>
      unwrap(api.POST('/config/components/{component}/apply', { params: { path: { component: component.name } }, body: { reason: reason || undefined, resolutions: answers } })),
    onSuccess: (r) => setJobId(r.job_id),
    onError: (e) => toast.error(errorMessage(e)),
  })

  // A note's correction goes into the draft of its file; the review runs again.
  const fix = useMutation({
    mutationFn: (n: { path: string; content: string }) =>
      unwrap(api.PUT('/config/components/{component}/draft/file', { params: { path: { component: component.name }, query: { path: n.path } }, body: { content: n.content } })),
    onSuccess: () => {
      toast.success('The draft was corrected')
      review.refetch()
    },
    onError: (e) => toast.error(errorMessage(e)),
  })

  const job = useJob(jobId)
  const done = !!job.data?.finished_at

  useEffect(() => {
    if (!done || !job.data) return
    qc.invalidateQueries({ queryKey: ['components'] })
    qc.invalidateQueries({ queryKey: ['component', component.name] })
    qc.invalidateQueries({ queryKey: ['file', component.name] })
    qc.invalidateQueries({ queryKey: ['services'] })
    if (component.name === 'chrony') {
      // The Chrony page's views read chronyd's configuration and state.
      qc.invalidateQueries({ queryKey: ['chrony-config'] })
      qc.invalidateQueries({ queryKey: ['chrony-status'] })
      qc.invalidateQueries({ queryKey: ['host-time'] })
    }
    if (job.data.status === 'succeeded') toast.success(`${component.title} configuration applied`)
    else toast.error(`${component.title}: apply ${job.data.status.replace('_', ' ')}`, { description: job.data.error })
  }, [done, job.data, qc, component.name, component.title])

  const r = review.data
  // Every conflict starts on its default answer: keep the live (hand-edited) line.
  useEffect(() => {
    if (!r) return
    let next: Record<string, string[]> | undefined
    for (const x of r.files ?? []) {
      const cs = x.conflicts ?? []
      if (!cs.length || cs.every((c) => c.answer)) continue
      next ??= { ...answers }
      next[x.path] = cs.map((c, i) => answers[x.path]?.[i] || c.answer || 'live')
    }
    if (next) setAnswers(next)
  }, [r, answers])
  const files = r?.files ?? []
  const f = files[Math.min(sel, Math.max(0, files.length - 1))]
  const v = r?.validation
  const notes = r?.notes ?? []
  const blocked = (v && !v.ok) || r?.conflicts || notes.some((n) => n.severity === 'error')

  return (
    <Dialog
      open={open}
      onOpenChange={(o) => {
        if (!o && apply.isPending) return
        onOpenChange(o)
      }}
      full
      title={jobId ? `Applying ${component.title} configuration` : `Review changes · ${component.title}`}
      description={jobId ? 'Each step is recorded. A failure restores the previous files and restarts the services with them.' : 'Compare the draft with the live files, check validation, then apply.'}
      footer={
        jobId ? (
          <Button variant={done ? 'primary' : 'secondary'} onClick={() => onOpenChange(false)} disabled={!done}>
            {done ? 'Close' : 'Working…'}
          </Button>
        ) : (
          <>
            <Input placeholder="Reason for this change (recorded in the audit log)" value={reason} onChange={(e) => setReason(e.target.value)} className="mr-auto max-w-lg" />
            <Button variant="ghost" onClick={() => onOpenChange(false)}>
              Cancel
            </Button>
            <Button variant="primary" onClick={() => apply.mutate()} loading={apply.isPending} disabled={!r || !!blocked}>
              Apply {r?.action === 'restart' ? '& restart' : r?.action === 'reload' ? '& reload' : ''}
            </Button>
          </>
        )
      }
    >
      {jobId ? (
        <div className="mx-auto max-w-2xl">
          {job.data ? (
            <>
              <div className="mb-3 flex items-center justify-between gap-3">
                <JobSummary job={job.data} />
                <Link to="/jobs/$id" params={{ id: String(job.data.id) }} className="text-[12.5px] text-accent hover:underline" onClick={() => onOpenChange(false)}>
                  Full log and file diffs
                </Link>
              </div>
              <JobSteps job={job.data} />
              {job.data.error && <ErrorBox error={job.data.error} className="mt-3" />}
            </>
          ) : (
            <Spinner />
          )}
        </div>
      ) : review.isLoading ? (
        <div className="grid h-full place-items-center">
          <div className="flex items-center gap-2 text-fg-muted">
            <Spinner /> Running validation…
          </div>
        </div>
      ) : review.error ? (
        <ErrorBox error={review.error} />
      ) : r ? (
        <div className="flex h-full min-h-0 flex-col gap-3">
          <div className="grid gap-3 lg:grid-cols-[1fr_1fr]">
            {v ? (
              v.ok ? (
                <Callout tone="ok" title="Validation passed">
                  <span className="mono">{v.command}</span> · {Math.round((v.duration ?? 0) / 1e6)} ms
                </Callout>
              ) : (
                <div className="rounded-md border border-err/30 bg-err-soft px-3 py-2 text-[12.5px]">
                  <p className="flex items-center gap-1.5 font-semibold text-err">
                    <XCircle className="size-4" /> Validation failed — this change can't be applied
                  </p>
                  {v.issues?.length ? (
                    <ul className="mt-1.5 space-y-1">
                      {v.issues.map((i, n) => (
                        <li key={n} className="mono text-[12px] text-fg">
                          {i.file && i.line ? (
                            <button className="text-accent hover:underline" onClick={() => onJump?.(i.file!, i.line!)}>
                              {i.file}:{i.line}
                            </button>
                          ) : null}{' '}
                          {i.message}
                        </li>
                      ))}
                    </ul>
                  ) : (
                    <pre className="mono mt-1.5 max-h-40 overflow-auto whitespace-pre-wrap text-[11.5px] text-fg-muted">{v.output}</pre>
                  )}
                </div>
              )
            ) : (
              <Callout tone="neutral" title="No native validator for this component">
                The files are checked for syntax where possible and the services are verified after the change.
              </Callout>
            )}
            {r.action !== 'none' ? (
              <Callout tone="warn" title={`${r.action === 'restart' ? 'Restarts' : 'Reloads'} ${r.units?.join(', ')}`}>
                {r.disruptive || 'The services are checked after the change and rolled back if they fail.'}
              </Callout>
            ) : (
              <Callout tone="info" title="No service restart needed" />
            )}
          </div>
          {notes.length > 0 && (
            <ul className="space-y-1.5 rounded-md border border-line px-3 py-2 text-[12.5px]">
              {notes.map((n, i) => (
                <li key={i} className="flex flex-wrap items-center gap-2">
                  {n.severity === 'error' ? <XCircle className="size-4 shrink-0 text-err" /> : <AlertTriangle className="size-4 shrink-0 text-warn" />}
                  <span className="mono text-[11.5px] text-fg-muted">{n.path.slice(n.path.lastIndexOf('/') + 1)}</span>
                  <span className="min-w-0 flex-1 text-fg">{n.message}</span>
                  {n.fix_label && n.fix_content != null && (
                    <Button size="sm" variant="secondary" loading={fix.isPending} onClick={() => fix.mutate({ path: n.path, content: n.fix_content ?? '' })}>
                      {n.fix_label}
                    </Button>
                  )}
                </li>
              ))}
            </ul>
          )}
          {files.some((x) => x.merged) && (
            <Callout tone="info" title="Merged onto a changed file">
              {MERGED_NOTE}
              {onHistory && (
                <>
                  {' '}
                  <button className="text-accent hover:underline" onClick={onHistory}>
                    Open the revision history
                  </button>
                  .
                </>
              )}
            </Callout>
          )}
          {files.some((x) => (x.conflicts ?? []).length > 0) && (
            <div className="rounded-md border border-warn/30 bg-warn-soft px-3 py-2 text-[12.5px]">
              <p className="flex items-center gap-1.5 text-fg">
                <ShieldAlert className="size-4 shrink-0 text-warn" />
                Both the live file and your draft changed the same line. Nothing is overwritten unless you choose your edit: by default the live (hand-edited) line stays.
              </p>
            </div>
          )}
          <div className="flex min-h-0 flex-1 overflow-hidden rounded-md border border-line">
            <SideNav count={files.length} className="border-r border-line bg-surface-2/50">
              {files.map((x, i) => (
                <button
                  key={x.path}
                  onClick={() => setSel(i)}
                  aria-current={i === sel ? 'true' : undefined}
                  title={x.path}
                  className={cn('flex w-full items-center gap-2 border-b border-line/60 px-3 py-2 text-left', i === sel ? 'bg-surface-3' : 'hover:bg-surface-2')}
                >
                  <FileDiff className={cn('size-3.5 shrink-0', x.conflict ? 'text-warn' : 'text-fg-subtle')} />
                  <SideNavLabel name={x.rel} title={x.path} className="mono text-[12px]" />
                  <span className="mono shrink-0 text-[11px] text-ok">+{x.added}</span>
                  <span className="mono shrink-0 text-[11px] text-err">−{x.removed}</span>
                </button>
              ))}
            </SideNav>
            <div className="min-w-0 flex-1">
              {f ? (
                <div className="flex h-full flex-col">
                  <div className="flex items-center gap-2 border-b border-line px-3 py-1.5 text-[12px] text-fg-muted">
                    <span className="mono">{f.path}</span>
                    {f.new && <Badge tone="accent">new file</Badge>}
                    {f.delete && <Badge tone="err">deleted</Badge>}
                    {f.merged && <Badge tone="info">merged onto a changed file</Badge>}
                    {f.conflict && (
                      <Badge tone="warn">
                        <AlertTriangle className="size-3" /> needs an answer
                      </Badge>
                    )}
                    <span className="ml-auto">live ← → draft</span>
                  </div>
                  {(f.conflicts ?? []).length > 0 && (
                    <ul className="max-h-48 space-y-2 overflow-auto border-b border-line px-3 py-2">
                      {(f.conflicts ?? []).map((c, i) => {
                        const ans = answers[f.path]?.[i] || c.answer || 'live'
                        const set = (v: string) => setAnswers((cur) => ({ ...cur, [f.path]: (f.conflicts ?? []).map((_, j) => (j === i ? v : cur[f.path]?.[j] || 'live')) }))
                        return (
                          <li key={i} className="text-[12px]">
                            <p className="text-fg-muted">{c.line ? `Line ${c.line}` : 'Whole file'}</p>
                            {(['live', 'mine'] as const).map((k) => (
                              <label key={k} className="flex items-start gap-2">
                                <input type="radio" name={`${f.path}#${i}`} checked={ans === k} onChange={() => set(k)} className="mt-1" />
                                <span className="min-w-0">
                                  <span className="font-medium">{k === 'live' ? 'Keep the live line (default)' : 'Use my edit'}</span>
                                  <pre className="mono whitespace-pre-wrap text-[11.5px] text-fg-muted">{(k === 'live' ? c.live : c.mine) || '(removed)'}</pre>
                                </span>
                              </label>
                            ))}
                          </li>
                        )
                      })}
                    </ul>
                  )}
                  <div className="min-h-0 flex-1">
                    <DiffViewer original={f.original} modified={f.modified} language={f.language} path={f.path} />
                  </div>
                </div>
              ) : (
                <div className="grid h-full place-items-center text-fg-muted">
                  <CheckCircle2 className="size-5" />
                </div>
              )}
            </div>
          </div>
        </div>
      ) : null}
    </Dialog>
  )
}
