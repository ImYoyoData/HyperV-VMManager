<script setup lang="ts">
import { computed } from "vue";
import { useRoute, useRouter } from "vue-router";
import { CompassOutline, HomeOutline } from "@vicons/ionicons5";
import PageHeader from "../components/PageHeader.vue";

const route = useRoute();
const router = useRouter();

/** 显示用户实际尝试访问的路径，方便对比是否拼错。 */
const attempted = computed(() => {
  const path = route.params.pathMatch;
  return Array.isArray(path) ? path.join("/") : String(path ?? "");
});
</script>

<template>
  <div>
    <PageHeader title="页面不存在" subtitle="这个地址没有对应的功能页面，可能是链接过期或拼写有误">
      <n-button size="small" @click="router.replace('/')">
        <template #icon>
          <n-icon :component="HomeOutline" />
        </template>
        返回总览
      </n-button>
    </PageHeader>

    <div class="empty-state not-found">
      <div class="empty-state-icon">
        <n-icon :component="CompassOutline" />
      </div>
      <div class="empty-state-title">找不到这个页面</div>
      <div class="empty-state-desc">
        请求的地址是
        <span class="path-text">{{ attempted || "/" }}</span>
        <br />
        可能原因：链接来自旧版本、虚拟机已被删除，或页面地址输错了一个字。
      </div>
      <div class="empty-state-actions">
        <n-button size="small" type="primary" @click="router.replace('/')">回到总览</n-button>
        <n-button size="small" @click="router.replace('/vms')">打开虚拟机列表</n-button>
      </div>
    </div>
  </div>
</template>

<style scoped>
.not-found {
  margin-top: 8px;
}
</style>
