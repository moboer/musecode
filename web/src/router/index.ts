import { createRouter, createWebHistory, type RouteRecordRaw } from 'vue-router'
import Login from '../pages/Login.vue'
import PluginAdmin from '../pages/PluginAdmin.vue'
import { pageRegistry } from '../pages/registry'

// Plugin UI hot-mounting (PRD §1.3): plugins register their routes at runtime
// with addRoute and remove them with removeRoute when disabled.
const baseRoutes: RouteRecordRaw[] = [
  { path: '/', redirect: '/plugins' },
  { path: '/login', name: 'login', component: Login },
  { path: '/plugins', name: 'plugins', component: PluginAdmin }
]

export const router = createRouter({
  history: createWebHistory(),
  routes: baseRoutes
})

export function mountPluginRoute(pluginId: string, route: RouteRecordRaw) {
  router.addRoute({ ...route, name: `plugin-${pluginId}-${String(route.name ?? route.path)}` })
}

export function unmountPluginRoutes(pluginId: string) {
  router.getRoutes()
    .filter(r => String(r.name ?? '').startsWith(`plugin-${pluginId}-`))
    .forEach(r => { if (r.name) router.removeRoute(r.name) })
}

// M09: one menu entry as returned by GET /api/menus.
export interface MenuEntry {
  path: string
  title: string
  icon?: string
  order: number
  parent?: string
  permission?: string
  component?: string
  plugin_id: string
}

// mountedMenus tracks menu paths currently mounted, so a menu that vanished
// (plugin disabled) can be unmounted when menus are re-synced.
const mountedMenus = new Map<string, string>() // path -> pluginId

// syncMenus fetches GET /api/menus and mounts/unmounts plugin pages to match.
// Returns the menus that were actually mounted (component registered).
// Called on app mount and on every navigation, so disabling a plugin removes
// its sidebar entry and route without a page reload.
export async function syncMenus(): Promise<MenuEntry[]> {
  const token = localStorage.getItem('sb_token')
  if (!token) return []
  let menus: MenuEntry[] = []
  try {
    const res = await fetch('/api/menus', { headers: { Authorization: `Bearer ${token}` } })
    const env = await res.json()
    menus = env.data ?? []
  } catch {
    return []
  }
  const wanted = new Map<string, MenuEntry>()
  for (const m of menus) {
    if (m.component && pageRegistry[m.component]) wanted.set(m.path, m)
  }
  for (const [path, pluginId] of [...mountedMenus]) {
    if (!wanted.has(path)) {
      unmountPluginRoutes(pluginId)
      for (const [p, pid] of [...mountedMenus]) if (pid === pluginId) mountedMenus.delete(p)
    }
  }
  for (const [path, m] of wanted) {
    if (mountedMenus.has(path)) continue
    mountPluginRoute(m.plugin_id, { path, name: path, component: pageRegistry[m.component as string] })
    mountedMenus.set(path, m.plugin_id)
  }
  return [...wanted.values()]
}

router.beforeEach((to) => {
  if (to.path !== '/login' && !localStorage.getItem('sb_token')) {
    return '/login'
  }
  return true
})
