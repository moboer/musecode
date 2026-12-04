// Page registry: menu Component names (declared in plugin manifests, M09)
// resolve to Vue components here. A menu whose component is not registered
// is not mounted and not shown in the sidebar.
import DemoEcho from './DemoEcho.vue'
import type { Component } from 'vue'

export const pageRegistry: Record<string, Component> = {
  DemoEcho
}
