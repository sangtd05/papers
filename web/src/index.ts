import '@fontsource/fira-sans/400.css'
import '@fontsource/fira-sans/400-italic.css'
import '@fontsource/fira-sans/600.css'
import '@fontsource/fira-sans/800.css'
import '@fontsource/alfa-slab-one/400.css'
import { defineWebApplication, Extension, AppMenuItemExtension } from '@opencloud-eu/web-pkg'
import { urlJoin } from '@opencloud-eu/web-client'
import { computed } from 'vue'
import type { RouteRecordRaw } from 'vue-router'
import App from './App.vue'
import './calino.css'

const appId = 'papers'

export default defineWebApplication({
  setup() {
    const appInfo = {
      id: appId,
      name: 'Papers',
      icon: 'file-text',
      color: '#A9553B'
    }
    const routes: RouteRecordRaw[] = [
      {
        path: '/',
        name: 'papers-root',
        component: App,
        meta: { authContext: 'user', title: 'Papers' }
      }
    ]
    const extensions = computed<Extension[]>(() => {
      const menuItems: AppMenuItemExtension[] = [
        {
          id: `app.${appId}.menuItem`,
          type: 'appMenuItem',
          label: () => appInfo.name,
          color: appInfo.color,
          icon: appInfo.icon,
          path: urlJoin(appId),
          priority: 15
        }
      ]
      return [...menuItems]
    })
    return { appInfo, routes, extensions }
  }
})
