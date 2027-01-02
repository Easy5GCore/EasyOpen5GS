// Live status: every status query on every page is a useLiveQuery. It is a
// TanStack useQuery that also subscribes to a "status:<name>" topic on the
// shared socket (lib/ws.ts): the server pushes the endpoint's JSON when it
// changes (within about 2 s of the change) and the hook puts it straight
// into the query cache. While the socket is down, the topic was denied, or
// the tab is hidden, it falls back to polling (never slower than 5 s while
// visible; nothing at all while hidden) and refetches once the tab shows
// again.
import { useEffect, useRef, useSyncExternalStore } from 'react'
import { useQuery, useQueryClient, type QueryClient, type QueryKey, type UseQueryOptions } from '@tanstack/react-query'
import { socket, type WsEvent } from './ws.ts'

/** FALLBACK_MS is the poll period while the socket cannot deliver the topic. */
export const FALLBACK_MS = 5000

/** What the socket needs from lib/ws.ts (a fake in tests). */
export interface LiveSocket {
  up: boolean
  subscribe(topic: string, h: (e: WsEvent) => void): () => void
  onStatus(l: (up: boolean) => void): () => void
}

export type LiveMode = 'set' | 'invalidate'

export interface AttachOptions {
  client: Pick<QueryClient, 'setQueryData' | 'invalidateQueries'>
  queryKey: QueryKey
  topic: string
  /** set (default): the event's data is the query's data. invalidate: the
   * query has parameters of its own (a filter, a page), so a change on the
   * topic reloads it instead. */
  mode?: LiveMode
  socket?: LiveSocket
  /** onHealth is told how the topic is doing: ok, denied (no permission:
   * it will never deliver) or error (its producer fails; it may recover). */
  onHealth?: (h: TopicHealth) => void
}

export type TopicHealth = 'ok' | 'denied' | 'error'

/**
 * attachLive subscribes to the topic and keeps the query fresh from its
 * events. It returns the function that unsubscribes.
 */
export function attachLive(o: AttachOptions): () => void {
  const sock = o.socket ?? socket
  let first = true
  return sock.subscribe(o.topic, (e) => {
    if (e.type === 'denied') return o.onHealth?.('denied')
    if (e.type === 'error') return o.onHealth?.('error')
    if (e.type === 'changed') return void o.client.invalidateQueries({ queryKey: o.queryKey })
    if (e.type !== 'update') return
    o.onHealth?.('ok')
    if ((o.mode ?? 'set') === 'set') {
      o.client.setQueryData(o.queryKey, e.data)
      return
    }
    // The first update after subscribing is the current value the query
    // already read; only later ones mean something changed.
    if (first) {
      first = false
      return
    }
    void o.client.invalidateQueries({ queryKey: o.queryKey })
  })
}

function subscribeUp(l: () => void) {
  return socket.onStatus(l)
}

/** useSocketUp is true while the live socket is connected. */
export function useSocketUp(): boolean {
  return useSyncExternalStore(subscribeUp, () => socket.up, () => false)
}

function subscribeVisible(l: () => void) {
  document.addEventListener('visibilitychange', l)
  return () => document.removeEventListener('visibilitychange', l)
}

function useTabVisible(): boolean {
  return useSyncExternalStore(subscribeVisible, () => document.visibilityState !== 'hidden', () => true)
}

export type UseLiveQueryOptions<T> = Omit<UseQueryOptions<T, Error, T, QueryKey>, 'queryKey' | 'queryFn' | 'refetchInterval' | 'refetchIntervalInBackground'> & {
  queryKey: QueryKey
  queryFn: () => Promise<T>
  topic: string
  mode?: LiveMode
  /** pollMs is the fallback poll period (3000-5000; default 5000). */
  pollMs?: number
}

/** useLiveQuery is useQuery that follows a status topic (see the file comment). */
export function useLiveQuery<T>(opts: UseLiveQueryOptions<T>) {
  const { topic, mode, pollMs, queryKey, ...rest } = opts
  const client = useQueryClient()
  const up = useSocketUp()
  const visible = useTabVisible()
  const topicOk = useTopicOk(topic)
  const live = up && topicOk
  const enabled = rest.enabled !== false
  const key = JSON.stringify(queryKey)
  const mounted = useRef(false)
  useEffect(() => {
    if (!enabled || !visible) return
    const off = attachLive({ client, queryKey, topic, mode, onHealth: (h) => setHealth(topic, h) })
    // Back from a hidden tab: read once now (the first mount already reads).
    if (mounted.current) void client.invalidateQueries({ queryKey, refetchType: 'active' })
    mounted.current = true
    return off
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [client, key, topic, mode, enabled, visible])
  return useQuery<T, Error, T, QueryKey>({
    ...rest,
    queryKey,
    refetchInterval: live ? false : Math.min(pollMs ?? FALLBACK_MS, FALLBACK_MS),
    refetchIntervalInBackground: false,
  })
}

// topicHealth remembers, for this page load, which topics cannot deliver
// (denied, or their producer fails), so their queries poll instead.
const topicHealth = new Map<string, TopicHealth>()
const healthListeners = new Set<() => void>()
function setHealth(topic: string, h: TopicHealth) {
  const cur = topicHealth.get(topic) ?? 'ok'
  if (cur === h || (cur === 'denied' && h === 'ok')) return
  topicHealth.set(topic, h)
  healthListeners.forEach((l) => l())
}
function useTopicOk(topic: string): boolean {
  return useSyncExternalStore(
    (l) => {
      healthListeners.add(l)
      return () => healthListeners.delete(l)
    },
    () => (topicHealth.get(topic) ?? 'ok') === 'ok',
    () => true,
  )
}
