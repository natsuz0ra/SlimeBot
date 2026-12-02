import { createRouter, createWebHistory } from 'vue-router'

const router = createRouter({
  history: createWebHistory(),
  routes: [
    {
      path: '/',
      name: 'home',
      redirect: '/chat/new_chat',
    },
    {
      path: '/chat/:sessionId?',
      name: 'chat',
      component: () => import('@/pages/HomePage.vue'),
    },
    {
      path: '/tasks',
      name: 'tasks',
      component: () => import('@/pages/HomePage.vue'),
    },
    {
      path: '/:pathMatch(.*)*',
      name: 'not-found',
      component: () => import('@/pages/NotFoundPage.vue'),
    },
  ],
})

router.afterEach(() => {
  document.title = 'SlimeBot'
})

export default router
