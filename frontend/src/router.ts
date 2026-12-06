import { createRouter, createWebHashHistory } from "vue-router";

const router = createRouter({
  history: createWebHashHistory(),
  routes: [
    {
      path: "/login",
      name: "login",
      component: () => import("./pages/LoginPage.vue"),
      meta: { title: "登录", public: true },
    },
    {
      path: "/",
      name: "dashboard",
      component: () => import("./pages/DashboardPage.vue"),
      meta: { title: "总览" },
    },
    {
      path: "/hosts",
      redirect: "/",
    },
    {
      path: "/vms/console",
      name: "console",
      component: () => import("./pages/ConsolePage.vue"),
      meta: { title: "远程桌面" },
    },
    {
      path: "/vms",
      name: "vms",
      component: () => import("./pages/VirtualMachinesPage.vue"),
      meta: { title: "虚拟机" },
    },
    {
      path: "/templates",
      name: "templates",
      component: () => import("./pages/TemplatesPage.vue"),
      meta: { title: "虚拟机模板" },
    },
    {
      path: "/leases",
      name: "leases",
      component: () => import("./pages/LeasesPage.vue"),
      meta: { title: "租期管理" },
    },
    {
      path: "/create",
      name: "create",
      component: () => import("./pages/CreateVMPage.vue"),
      meta: { title: "新建虚拟机" },
    },
    {
      path: "/clone",
      name: "clone",
      component: () => import("./pages/CloneVMPage.vue"),
      meta: { title: "克隆虚拟机" },
    },
    {
      path: "/tasks",
      name: "tasks",
      component: () => import("./pages/TasksPage.vue"),
      meta: { title: "任务队列" },
    },
    {
      path: "/network",
      name: "network",
      component: () => import("./pages/NetworksPage.vue"),
      meta: { title: "虚拟交换机" },
    },
    {
      path: "/portforward",
      name: "portforward",
      component: () => import("./pages/PortForwardPage.vue"),
      meta: { title: "端口转发" },
    },
    {
      path: "/tunnel",
      name: "tunnel",
      component: () => import("./pages/TunnelPage.vue"),
      meta: { title: "内网穿透" },
    },
    {
      path: "/setup",
      name: "setup",
      component: () => import("./pages/SetupPage.vue"),
      meta: { title: "环境检查" },
    },
    {
      path: "/host",
      name: "host",
      component: () => import("./pages/HostToolsPage.vue"),
      meta: { title: "主机与工具" },
    },
    {
      path: "/api-docs",
      name: "api-docs",
      component: () => import("./pages/ApiDocsPage.vue"),
      meta: { title: "API 文档" },
    },
    {
      path: "/settings",
      name: "settings",
      component: () => import("./pages/SettingsPage.vue"),
      meta: { title: "设置" },
    },
    {
      path: "/:pathMatch(.*)*",
      name: "not-found",
      component: () => import("./pages/NotFoundPage.vue"),
      meta: { title: "页面不存在" },
    },
  ],
});

export default router;
