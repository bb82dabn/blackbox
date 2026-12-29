import { useEffect } from 'react'
import { useQuery } from '@tanstack/react-query'
import { apiGet } from '@/lib/api'
import type { Host } from '@/lib/types'
import { useAppStore } from '@/store/app'

export function useHosts() {
  const setHosts = useAppStore((s) => s.setHosts)
  const query = useQuery({
    queryKey: ['hosts'],
    queryFn: () => apiGet<{ hosts: Host[] }>('/api/v1/hosts'),
    refetchInterval: 15_000,
  })
  useEffect(() => {
    if (query.data?.hosts) setHosts(query.data.hosts)
  }, [query.data, setHosts])
  return query
}

export function useSelectedHost(): Host | undefined {
  const hosts = useAppStore((s) => s.hosts)
  const id = useAppStore((s) => s.selectedHostId)
  return hosts.find((h) => h.id === id)
}
