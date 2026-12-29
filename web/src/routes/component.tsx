import { useCallback, useEffect, useMemo, useState } from 'react'
import { useParams } from '@tanstack/react-router'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { toast } from 'sonner'
import {
  AlertTriangle,
  FileCode2,
  FileText,
  FolderOpen,
  GitMerge,
  History,
  Save,
  Trash2,
  Undo2,
} from 'lucide-react'
import { api, errorMessage, unwrap, type ManagedFile } from '@/lib/api'
import { useCan } from '@/lib/auth'
import { socket } from '@/lib/ws'
import { cn } from '@/lib/utils'
import { Badge, Button, Confirm, Dot, Empty, ErrorBox, PageActionBar, PageDocs, Spinner, Tip } from '@/components/ui'
import { CodeEditor, type EditorCatalog } from '@/components/monaco/editors'
import { SideNav, SideNavLabel } from '@/components/layout/SidePanel'
import { SettingsView, type SettingChange } from '@/components/config/SettingsView'
import { ReviewDialog } from '@/components/config/ReviewDialog'
import { StaleDraftBanner } from '@/components/config/StaleDraft'
import { MERGED_NOTE } from '@/lib/staledraft'
import { HistoryDialog, type HistoryTab } from '@/components/config/HistoryDialog'
import { serviceLabel, serviceTone, useServices } from './services'
import { BindBanner } from '@/components/dns/BindBanner'
import { ChronyTimePanel, type ChronyView } from '@/components/chrony/TimePanel'
import { ChronyStatusPanel } from '@/components/chrony/ChronyStatus'
import { ChronySettingsPanel } from '@/components/chrony/ChronySettings'
import { SectionLayout } from '@/components/layout/SectionLayout'
import { useSectionTab } from '@/components/layout/useSectionTab'
import { pageSections } from '@/lib/sections'

type Mode = 'settings' | 'advanced'
type SectionId = 'time' | 'status' | 'settings' | 'files' | 'advanced'


function FileTree({ files, selected, onSelect }: { files: ManagedFile[]; selected?: string; onSelect: (p: string) => void }) {
  const groups = useMemo(() => {
    const m = new Map<string, ManagedFile[]>()
    for (const f of files) {
      const i = f.rel.lastIndexOf('/')
      const dir = f.rel.startsWith('/') ? f.rel.slice(0, i) || '/' : i >= 0 ? f.rel.slice(0, i) : ''
      m.set(dir, [...(m.get(dir) ?? []), f])
    }
    return [...m.entries()].sort((a, b) => a[0].localeCompare(b[0]))
  }, [files])
  return (
    <div className="py-1.5">
      {groups.map(([dir, list]) => (
        <div key={dir || '.'} className="mb-1">
          {dir && (
            <p className="mono flex items-center gap-1.5 px-3 pb-0.5 pt-2 text-[11px] text-fg-subtle">
              <FolderOpen className="size-3 shrink-0" />
              <SideNavLabel name={dir} />
            </p>
          )}
          {list.map((f) => {
            const name = f.rel.slice(f.rel.lastIndexOf('/') + 1)
            return (
              <button
                key={f.path}
                onClick={() => onSelect(f.path)}
                aria-current={selected === f.path ? 'true' : undefined}
                className={cn(
                  'flex w-full items-center gap-2 px-3 py-1 text-left text-[12.5px]',
                  dir && 'pl-6',
                  selected === f.path ? 'bg-surface-3 text-fg' : 'text-fg-muted hover:bg-surface-2 hover:text-fg',
                )}
                title={f.path}
              >
                {f.format ? <FileCode2 className={cn('size-3.5 shrink-0', selected === f.path ? 'text-accent' : 'text-fg-subtle')} /> : <FileText className="size-3.5 shrink-0 text-fg-subtle" />}
                <SideNavLabel name={name} title={f.path} className="mono" />
                {f.drift && (
                  <Tip content="Changed outside EasyOpen5GS; not yet recorded">
                    <AlertTriangle className="size-3 shrink-0 text-warn" />
                  </Tip>
                )}
                {f.in_draft && (
                  <Tip content={f.draft_stale ? 'Draft made against an older file: rebase or discard it' : 'Has unapplied changes'}>
                    <span className="size-1.5 shrink-0 rounded-full bg-warn" />
                  </Tip>
                )}
              </button>
            )
          })}
        </div>
      ))}
    </div>
  )
}

export function ComponentPage() {
  const { component } = useParams({ strict: false }) as { component: string }
  const can = useCan()
  const qc = useQueryClient()
  const canWrite = can('config.write')
  const canAdvanced = can('config.advanced')

  const comp = useQuery({
    queryKey: ['component', component],
    queryFn: () => unwrap(api.GET('/config/components/{component}', { params: { path: { component } } })),
  })
  const services = useServices()
  const [selected, setSelected] = useState<string>()
  const isChrony = component === 'chrony'
  const baseSections = pageSections<SectionId>(isChrony ? '/config/chrony' : '/config/$component')
  const [tab, setTab] = useSectionTab<SectionId>(`/config/${component}`, baseSections, isChrony ? 'time' : 'settings')
  // The chrony panels (Time, Status, Settings) are not file views; the others show a file in Settings or Advanced.
  const panel: ChronyView | undefined = isChrony && (tab === 'time' || tab === 'status' || tab === 'settings') ? tab : undefined
  // The NTP service address the Status view names (the Settings view reads the same query).
  const chronyNTP = useQuery({
    queryKey: ['chrony-config'],
    queryFn: () => unwrap(api.GET('/chrony/config')),
    enabled: component === 'chrony' && panel === 'status',
  })
  const [buffer, setBuffer] = useState<string>()
  const [jumpLine, setJumpLine] = useState<number>()
  const [reviewOpen, setReviewOpen] = useState(false)
  const [historyOpen, setHistoryOpen] = useState(false)
  const [historyTab, setHistoryTab] = useState<HistoryTab>('versions')
  const openHistory = (tab: HistoryTab) => {
    setHistoryTab(tab)
    setHistoryOpen(true)
  }
  const [discardOpen, setDiscardOpen] = useState(false)

  const files = comp.data?.files ?? []
  useEffect(() => {
    if (!files.length) return
    if (!selected || !files.some((f) => f.path === selected)) {
      const entry = files.find((f) => comp.data?.entry && f.rel === comp.data.entry) ?? files.find((f) => f.format) ?? files[0]
      setSelected(entry.path)
    }
  }, [files, selected, comp.data?.entry])

  const [allModules, setAllModules] = useState(false)
  const file = useQuery({
    queryKey: ['file', component, selected, allModules],
    queryFn: () =>
      unwrap(api.GET('/config/components/{component}/file', { params: { path: { component }, query: { path: selected!, all_modules: allModules || undefined } } })),
    enabled: !!selected,
    // Keep showing the file while the "all modules" view loads.
    placeholderData: (prev, prevQuery) => (prevQuery?.queryKey[2] === selected ? prev : undefined),
  })
  // Files without a settings view open in the editor.
  const noSettingsView = !!file.data && !file.data.format
  const mode: Mode = tab === 'advanced' || noSettingsView ? 'advanced' : 'settings'
  const navItems = baseSections.map((i) => ((i.id === 'settings' && !isChrony) || i.id === 'files' ? { ...i, hidden: noSettingsView } : i))
  const current: SectionId = panel ?? (mode === 'advanced' ? 'advanced' : isChrony ? 'files' : 'settings')
  // The settings catalog of the file's project: static per EasyOpen5GS build.
  const project = file.data?.catalog?.project as 'open5gs' | 'freediameter' | 'chrony' | 'bind' | 'mongodb' | 'mariadb' | undefined
  const docs = useQuery({
    queryKey: ['catalog-docs', project, component],
    queryFn: () => unwrap(api.GET('/config/catalog/{project}', { params: { path: { project: project! }, query: { component } } })),
    enabled: !!project,
    staleTime: Infinity,
    gcTime: Infinity,
  })
  const docsMap = useMemo(() => (docs.data ? new Map(docs.data.entries.map((e) => [e.key, e])) : undefined), [docs.data])
  // The Advanced editor's completion, hover and validation: the catalog, and
  // for YAML files the JSON Schema generated from it.
  const schemaProject = project === 'open5gs' || project === 'mongodb' ? project : undefined
  const schema = useQuery({
    queryKey: ['catalog-schema', schemaProject, component],
    queryFn: () => unwrap(api.GET('/config/catalog/{project}/schema', { params: { path: { project: schemaProject! }, query: { component } } })),
    enabled: !!schemaProject && mode === 'advanced',
    staleTime: Infinity,
    gcTime: Infinity,
  })
  const editorCatalog = useMemo<EditorCatalog | undefined>(
    () => (docs.data && project ? { project, component, title: docs.data.title, entries: docs.data.entries } : undefined),
    [docs.data, project, component],
  )
  const effective = file.data ? (file.data.draft ?? file.data.live) : ''
  const dirty = buffer !== undefined && buffer !== effective


  useEffect(() => {
    setBuffer(undefined)
  }, [selected, file.data?.draft, file.data?.live_sha])


  useEffect(() => {
    return socket.subscribe(`config:${component}`, (e) => {
      qc.invalidateQueries({ queryKey: ['component', component] })
      qc.invalidateQueries({ queryKey: ['components'] })
      if (component === 'chrony') qc.invalidateQueries({ queryKey: ['chrony-config'] })
      if (e.type === 'external_change') {
        const d = e.data as { path?: string }
        toast.warning('A managed file changed outside EasyOpen5GS', { description: d.path })
        qc.invalidateQueries({ queryKey: ['file', component] })
      }
    })
  }, [component, qc])

  const refresh = useCallback(() => {
    qc.invalidateQueries({ queryKey: ['file', component, selected] })
    if (component === 'chrony') qc.invalidateQueries({ queryKey: ['chrony-config'] })
    qc.invalidateQueries({ queryKey: ['component', component] })
    qc.invalidateQueries({ queryKey: ['components'] })
  }, [qc, component, selected])

  const changeSetting = useMutation({
    mutationFn: (cs: SettingChange[]) =>
      unwrap(
        api.POST('/config/components/{component}/draft/settings', {
          params: { path: { component }, query: { path: selected!, all_modules: allModules || undefined } },
          body: { changes: cs },
        }),
      ),
    onSuccess: (fc, cs) => {
      qc.setQueryData(['file', component, selected, allModules], fc)
      const c = cs[0]
      const name = c.name || c.key.slice(c.key.indexOf(':') + 1).replace(/#\d+$/, '')
      if (c.secret) {
        toast.success(`Secret ${name} stored`, { description: 'The draft holds only a placeholder; the value is written when you apply.' })
        qc.invalidateQueries({ queryKey: ['secrets'] })
      } else if (c.kind === 'remove-entry') toast.success(`Removed ${name} from the draft`)
      else if (cs.length > 1) toast.success(`Added ${name.replace(/\.[^.]*$/, '')} to the draft`)
      else if (c.create) toast.success(`Added ${name} to the draft`)
      qc.invalidateQueries({ queryKey: ['component', component] })
      qc.invalidateQueries({ queryKey: ['components'] })
    },
    onError: (e) => toast.error(errorMessage(e)),
  })

  const saveDraft = useMutation({
    mutationFn: (content: string) => unwrap(api.PUT('/config/components/{component}/draft/file', { params: { path: { component }, query: { path: selected! } }, body: { content } })),
    onSuccess: () => {
      toast.success('Saved to draft')
      refresh()
    },
    onError: (e) => toast.error(errorMessage(e)),
  })

  const discard = useMutation({
    mutationFn: (path?: string) => unwrap(api.DELETE('/config/components/{component}/draft', { params: { path: { component }, query: { path } } })),
    onSuccess: () => {
      toast.success('Draft discarded')
      setDiscardOpen(false)
      refresh()
      qc.invalidateQueries({ queryKey: ['file', component] })
    },
    onError: (e) => toast.error(errorMessage(e)),
  })

  const onSelect = async (id: SectionId) => {
    if (id === current) return
    if (mode === 'advanced' && !panel && dirty && buffer !== undefined) {
      await saveDraft.mutateAsync(buffer)
    }
    setTab(id)
  }

  const jumpTo = (line: number) => {
    setTab('advanced')
    setJumpLine(undefined)
    requestAnimationFrame(() => setJumpLine(line))
  }

  const jumpToFile = (p: string, line: number) => {
    const root = comp.data?.root
    const abs = p.startsWith('/') ? p : root ? `${root}/${p}` : p
    const match = files.find((f) => f.path === abs || f.path.endsWith('/' + p))
    if (match) {
      setReviewOpen(false)
      setSelected(match.path)
      jumpTo(line)
    }
  }

  const draftFiles = files.filter((f) => f.in_draft).length
  const units = (services.data ?? []).filter((s) => comp.data?.units?.includes(s.name))

  if (comp.isLoading) {
    return (
      <div className="grid h-64 place-items-center">
        <Spinner />
      </div>
    )
  }
  if (comp.error) return <ErrorBox error={comp.error} className="m-6" />
  const c = comp.data!
  // The draft's buttons: Discard only while there is a draft, Review & apply
  // disabled without one (as in EasyIMS).
  const draftButtons = (variant: 'primary' | 'outline') => (
    <>
      {draftFiles > 0 && canWrite && (
        <Button variant="ghost" size="sm" onClick={() => setDiscardOpen(true)}>
          <Trash2 className="size-3.5" /> Discard draft
        </Button>
      )}
      <Button variant={variant} size={variant === 'outline' ? 'sm' : undefined} disabled={!draftFiles || !canWrite || c.busy} onClick={() => setReviewOpen(true)}>
        Review & apply{draftFiles ? ` · ${draftFiles} file${draftFiles > 1 ? 's' : ''}` : ''}
      </Button>
    </>
  )

  return (
    <SectionLayout id={`config.${component}`} title={c.title} sections={navItems} current={current} onSelect={(id) => void onSelect(id)}>
    <div className="flex h-full flex-col">
      {/* Header */}
      <div className="flex flex-wrap items-center gap-x-6 gap-y-2 border-b border-line bg-surface/50 px-5 py-3">
        <div className="min-w-0">
          <div className="flex items-center gap-2">
            <h1 className="text-[17px] font-semibold tracking-tight">{c.title}</h1>
            <PageDocs />
            <Badge>{c.group}</Badge>
            {c.busy && <Badge tone="info">applying…</Badge>}
          </div>
          <p className="mono mt-0.5 text-[12px] text-fg-subtle">{c.root || c.files?.map((f) => f.path).join(', ')}</p>
        </div>
        <div className="flex flex-wrap items-center gap-3">
          {units.map((u) => (
            <span key={u.name} className="flex items-center gap-1.5 text-[12px] text-fg-muted">
              <Dot tone={serviceTone(u)} />
              <span className="mono">{u.name.replace('.service', '')}</span>
              <span className="text-fg-subtle">{serviceLabel(u)}</span>
            </span>
          ))}
        </div>
        <div className="ml-auto flex items-center gap-2">
          <Button variant="secondary" size="sm" onClick={() => openHistory('versions')} title="Versions of this component and the revisions of each file, with one-click rollback">
            <History className="size-3.5" /> History
          </Button>
        </div>
      </div>

      {c.error && <ErrorBox error={c.error} className="mx-5 mt-3" />}
      {component === 'dns' && <BindBanner />}
      {panel === 'time' ? (
        <ChronyTimePanel bar={draftFiles > 0 && canWrite ? draftButtons('outline') : undefined} />
      ) : panel === 'status' ? (
        <ChronyStatusPanel ntpAddress={chronyNTP.data?.ntp.address || undefined} />
      ) : panel === 'settings' ? (
        <ChronySettingsPanel canWrite={canWrite} canAdvanced={canAdvanced} busy={c.busy} />
      ) : files.length === 0 ? (
        <Empty icon={<FolderOpen className="size-6" />} title="No configuration files found">
          {c.title} isn't installed or provisioned on this host yet. Run its setup wizard first.
        </Empty>
      ) : (
        <div className="flex min-h-0 flex-1">
          <SideNav id={`config.${component}`} count={files.length} className="border-r border-line bg-surface/40">
            {/* The file list is navigation: it stays usable on a read-only (owned) page. */}
            <div data-owned-allow data-keep-enabled>
              <FileTree
                files={files}
                selected={selected}
                onSelect={setSelected}
              />
            </div>
          </SideNav>
          <section className="flex min-w-0 flex-1 flex-col">
            {/* File toolbar: the file and the file's own draft (Settings | Advanced are in the page's navbar) */}
            <div className="grid grid-cols-[minmax(0,1fr)_auto_minmax(0,1fr)] items-center gap-3 border-b border-line px-4 py-2">
              <div className="flex min-w-0 items-center gap-2">
                <span className="mono truncate text-[12px] text-fg-muted" title={selected}>{selected}</span>
                {file.data?.in_draft && <Badge tone="warn">draft</Badge>}
                {mode === 'advanced' && !canAdvanced && <Badge>read-only</Badge>}
              </div>
              <span aria-hidden />
              <div className="flex items-center justify-end gap-1.5">
                {file.data?.in_draft && canWrite && (
                  <Button variant="ghost" size="sm" onClick={() => discard.mutate(selected)} title="Discard this file's draft">
                    <Trash2 className="size-3.5" />
                  </Button>
                )}
              </div>
            </div>
            {file.data?.draft_merged && !file.data?.draft_stale && (
              <div className="flex items-center gap-2 border-b border-info/40 bg-info-soft px-4 py-1.5 text-[12.5px] text-fg">
                <GitMerge className="size-3.5 shrink-0 text-info" />
                <span className="min-w-0 flex-1">{MERGED_NOTE}</span>
                <button className="shrink-0 text-accent hover:underline" onClick={() => openHistory('versions')}>
                  Revision history
                </button>
              </div>
            )}
            {file.data?.draft_stale && selected && (
              <StaleDraftBanner
                component={component}
                path={selected}
                canWrite={canWrite}
                onDone={() => {
                  setBuffer(undefined)
                  refresh()
                }}
              />
            )}
            {file.data?.drift && (
              <div className="flex items-center gap-2 border-b border-warn/30 bg-warn-soft px-4 py-1.5 text-[12.5px] text-warn">
                <AlertTriangle className="size-3.5" /> This file was changed outside EasyOpen5GS. The change is being recorded as a revision; EasyOpen5GS never reverts it automatically.
              </div>
            )}
            <div className="min-h-0 flex-1">
              {file.isLoading ? (
                <div className="grid h-full place-items-center">
                  <Spinner />
                </div>
              ) : file.error ? (
                <ErrorBox error={file.error} className="m-4" />
              ) : file.data ? (
                mode === 'settings' && file.data.format ? (
                  <SettingsView
                    key={selected}
                    settings={file.data.settings ?? []}
                    format={file.data.format}
                    catalog={file.data.catalog}
                    docs={docsMap}
                    docsTitle={docs.data ? `${docs.data.title}` : undefined}
                    docsSources={docs.data?.sources}
                    docsLoading={docs.isLoading}
                    allModules={allModules}
                    onAllModulesChange={setAllModules}
                    canEdit={canWrite && !c.busy && !changeSetting.isPending}
                    canSecrets={canAdvanced}
                    onChange={(ch) => changeSetting.mutate([ch])}
                    onChangeMany={(chs) => changeSetting.mutate(chs)}
                    onJumpToLine={jumpTo}
                    onOpenFile={setSelected}
                    parseError={file.data.parse_error}
                  />
                ) : (
                  <CodeEditor
                    key={selected}
                    path={`inmemory://edit${selected}`}
                    value={buffer ?? effective}
                    language={file.data.language}
                    readOnly={!canAdvanced || c.busy}
                    onChange={setBuffer}
                    revealLine={jumpLine}
                    onSave={() => buffer !== undefined && dirty && saveDraft.mutate(buffer)}
                    catalog={editorCatalog}
                    schema={schema.data}
                    original={file.data.live}
                  />
                )
              ) : null}
            </div>
          </section>
        </div>
      )}

      {/* The page's one bottom bar (the Chrony Time view draws it with its own Save) */}
      {panel !== 'time' && (
        <PageActionBar className="mt-0 shrink-0">
          {mode === 'advanced' && canAdvanced && files.length > 0 && (
            <>
              {dirty && (
                <Badge tone="warn">
                  <Dot tone="warn" /> unsaved edits
                </Badge>
              )}
              {dirty && (
                <Button variant="ghost" size="sm" onClick={() => setBuffer(undefined)} title="Drop the edits made in the editor since the last save">
                  <Undo2 className="size-3.5" /> Revert edits
                </Button>
              )}
              <Button variant="outline" size="sm" disabled={!dirty || c.busy} loading={saveDraft.isPending} onClick={() => buffer !== undefined && saveDraft.mutate(buffer)} title="Save the editor's text to the draft (Ctrl+S)">
                <Save className="size-3.5" /> Save to draft
              </Button>
            </>
          )}
          {draftButtons('primary')}
        </PageActionBar>
      )}

      {reviewOpen && <ReviewDialog component={c} open={reviewOpen} onOpenChange={setReviewOpen} onJump={jumpToFile} onHistory={() => { setReviewOpen(false); openHistory('versions') }} />}
      {historyOpen && (
        <HistoryDialog
          component={component}
          title={c.title}
          open={historyOpen}
          onOpenChange={setHistoryOpen}
          tab={historyTab}
          onTabChange={setHistoryTab}
          file={
            selected && file.data
              ? { path: selected, rel: file.data.rel, live: file.data.live, language: file.data.language, drift: file.data.drift }
              : undefined
          }
          canWrite={canWrite}
          drift={files.some((f) => f.drift)}
        />
      )}
      <Confirm open={discardOpen} onOpenChange={setDiscardOpen} title="Discard the whole draft?" danger confirmLabel="Discard" loading={discard.isPending} onConfirm={() => discard.mutate(undefined)}>
        Unapplied changes to {draftFiles} file{draftFiles === 1 ? '' : 's'} of {c.title} will be lost. The live configuration isn't affected.
      </Confirm>
    </div>
    </SectionLayout>
  )
}
