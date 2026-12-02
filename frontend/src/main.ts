import { createApp } from "vue";
import { createPinia } from "pinia";
import App from "./App.vue";
import router from "./router";
import "./styles.css";

// 每个页面同步浏览器标签标题，方便多开标签时区分，也让书签可辨认。
router.afterEach((to) => {
  const title = typeof to.meta?.title === "string" ? to.meta.title : "";
  document.title = title ? `${title} · Hyper-V 管理助手` : "Hyper-V 管理助手";
});

createApp(App).use(createPinia()).use(router).mount("#app");
