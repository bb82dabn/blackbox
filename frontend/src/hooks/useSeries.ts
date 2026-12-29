import { useQuery } from '@tanstack/react-query'
import { apiGet, qs } from '@/lib/api'
import type { SeriesResult } from '@/lib/types'

export function useSeries(hostId: string, metrics: string[], from: number, to: number, opts: { enabled?: boolean; res?: number; entity?: string } = {}) {
  const clean = metrics.filter(Boolean).sort()
  const query = useQuery({
    queryKey: ['series', hostId, clean.join(','), from, to, opts.res ?? 0, opts.entity ?? ''],
    queryFn: async () => {
      const r = await apiGet<any>(`/api/v1/hosts/${hostId}/series${qs({ metric: clean.join(','), from, to, res: opts.res, entity: opts.entity })}`)
      if (Array.isArray(r?.series)) return r.series as SeriesResult[]
      if (r?.metric) return [r as SeriesResult]
      return [] as SeriesResult[]
    },
    enabled: (opts.enabled ?? true) && !!hostId && clean.length > 0 && from > 0 && to > from,
  })
  return { ...query, series: query.data || ([] as SeriesResult[]) }
}

export function seriesPoints(series: SeriesResult | undefined): { x: number[]; values: (number | null)[] } {
  if (!series?.points?.length) return { x: [], values: [] }
  return { x: series.points.map((p) => p.ts), values: series.points.map((p) => p.avg) }
}
