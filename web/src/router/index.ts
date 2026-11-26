import { createRouter, createWebHistory, type RouteRecordRaw } from 'vue-router'
import Login from '../pages/Login.vue'
import PluginAdmin from '../pages/PluginAdmin.vue'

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

router.beforeEach((to) => {
  if (to.path !== '/login' && !localStorage.getItem('sb_token')) {
    return '/login'
  }
  return true
})
