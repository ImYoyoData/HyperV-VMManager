<script setup lang="ts">
import { computed } from "vue";
import { useRouter } from "vue-router";
import { useMessage } from "naive-ui";
import { CopyOutline } from "@vicons/ionicons5";
import PageHeader from "../components/PageHeader.vue";
import { useAppStore } from "../stores/app";
import { copyText as clipboardCopy } from "../utils/clipboard";

const router = useRouter();
const message = useMessage();
const app = useAppStore();

interface ApiParam {
  name: string;
  type: string;
  required?: string;
  description: string;
}

interface ApiEndpoint {
  method: "GET" | "POST" | "PATCH" | "DELETE";
  path: string;
  title: string;
  description: string;
  params?: ApiParam[];
  body?: ApiParam[];
  response?: string;
  example?: string;
}

interface ApiGroup {
  title: string;
  description: string;
  endpoints: ApiEndpoint[];
}

const groups: ApiGroup[] = [
  {
    title: "基础信息",
    description: "鉴权、本机能力与网络信息查询。所有请求都需要 Bearer Token。",
    endpoints: [
      {
        method: "GET",
        path: "/api/v1/health",
        title: "健康检查",
        description: "用于检测 API 服务是否在线。不返回业务数据。",
        response: `{"status":"ok","time":"2026-11-26T15:30:00+08:00"}`,
      },
      {
        method: "GET",
        path: "/api/v1/host",
        title: "本机信息",
        description:
          "返回本机名称、操作系统、Hyper-V 版本、CPU、内存、默认虚拟机目录与增强会话状态。",
        response: `{"computerName":"YOYO","osName":"Windows 11 Pro 10.0.26100","hyperVVersion":"2.0.0.0","logicalProcessors":16,"totalMemoryMB":32768,"enhancedSessionEnabled":true,...}`,
      },
      {
        method: "GET",
        path: "/api/v1/capabilities",
        title: "主机能力",
        description:
          "返回当前宿主机支持的高级配置：嵌套虚拟化、TPM、安全启动、VMQ、SR-IOV、IPsec 卸载、VBS 等。前端据此隐藏不支持的选项。",
        response: `{"buildNumber":26100,"nestedVirtualization":true,"tpm":true,"secureBoot":true,"secureBootTemplates":["MicrosoftWindows","MicrosoftUEFICertificateAuthority"],"vmq":true,"sriov":false,"ipsecOffload":false,"vbs":true}`,
      },
      {
        method: "GET",
        path: "/api/v1/switches",
        title: "虚拟交换机列表",
        description: "返回所有虚拟交换机及类型、上行网卡、管理 OS 状态。",
        response: `{"items":[{"name":"Default Switch","switchType":"Internal","allowManagementOS":true,...}]}`,
      },
      {
        method: "GET",
        path: "/api/v1/capacity",
        title: "本机容量",
        description:
          "汇总本机的 CPU、内存、磁盘总量与已分配/剩余情况，用于新建虚拟机前判断资源是否足够。",
        response: `{"hostID":"local","logicalProcessors":16,"allocatedCPU":4,"availableCPU":12,"totalMemoryMB":32768,"allocatedMemoryMB":8192,"availableMemoryMB":20160,"disks":[...]}`,
      },
      {
        method: "GET",
        path: "/api/v1/nat",
        title: "NAT 网络列表",
        description: "返回本机的 Windows NAT 实例、内部交换机、主机 IP 与静态端口映射。",
        response: `{"items":[{"name":"NAT-Internal","prefix":"192.168.100.0/24","hostIP":"192.168.100.1","switchName":"NAT-Internal","active":true}]}`,
      },
      {
        method: "GET",
        path: "/api/v1/tunnel",
        title: "内网穿透状态",
        description: "返回内置 frpc 客户端是否启用、运行、已连接，以及 frps 地址与公网映射地址。",
        response: `{"enabled":true,"running":true,"connected":true,"serverAddr":"frp.example.com:7000","remoteAddr":"frp.example.com:17890"}`,
      },
      {
        method: "GET",
        path: "/api/v1/skill.md",
        title: "AI 技能包（匿名）",
        description:
          "返回一份 Markdown 格式的 API 技能包，可直接交给其他 AI 作为上下文。该接口不需要 Token。",
      },
    ],
  },
  {
    title: "虚拟机查询与电源",
    description: "查询虚拟机状态，或提交电源任务。电源操作是异步任务。",
    endpoints: [
      {
        method: "GET",
        path: "/api/v1/vms",
        title: "虚拟机列表",
        description:
          "返回所有虚拟机，包含状态、代数、CPU、内存、运行时长、网络适配器、磁盘与 DVD 信息。",
        response: `{"items":[{"name":"win11","state":"Running","generation":2,"processorCount":4,"memoryStartupMB":4096,"networks":[...]}]}`,
      },
      {
        method: "GET",
        path: "/api/v1/vms/{name}",
        title: "虚拟机详情",
        description: "按名称查询单台虚拟机。名称需要 URL 编码。",
        params: [{ name: "name", type: "string（路径）", required: "是", description: "虚拟机名称" }],
      },
      {
        method: "GET",
        path: "/api/v1/vms/{name}/suggest-clone-path",
        title: "建议克隆目录",
        description: "返回源虚拟机所在目录，用于克隆向导的“跟随源机”选项。",
        params: [{ name: "name", type: "string（路径）", required: "是", description: "源虚拟机名称" }],
        response: `{"directory":"D:\\\\VMs"}`,
      },
      {
        method: "POST",
        path: "/api/v1/vms/{name}/power",
        title: "电源操作",
        description: "提交启动、关机、强制断电、保存、暂停、恢复或重启任务。",
        params: [
          { name: "name", type: "string（路径）", required: "是", description: "虚拟机名称" },
        ],
        body: [
          {
            name: "action",
            type: "string",
            required: "是",
            description:
              "start 启动 | stop 正常关机 | turnoff 强制断电 | save 保存状态 | pause 暂停 | resume 恢复 | restart 重启",
          },
        ],
        response: `202 Accepted，返回 queued 状态的任务对象`,
        example: `curl -X POST http://127.0.0.1:17890/api/v1/vms/win11/power \\
  -H "Authorization: Bearer <token>" \\
  -H "Content-Type: application/json" \\
  -d '{"action":"start"}'`,
      },
      {
        method: "GET",
        path: "/api/v1/vms/{name}/checkpoints",
        title: "快照列表",
        description: "返回虚拟机的全部检查点，按创建时间倒序。",
        params: [
          { name: "name", type: "string（路径）", required: "是", description: "虚拟机名称" },
        ],
        response: `{"items":[{"name":"clean","id":"...","createdAt":"2026-12-06T10:00:00Z","isCurrent":false}]}`,
        example: `curl http://127.0.0.1:17890/api/v1/vms/win11/checkpoints \
  -H "Authorization: Bearer <token>"`,
      },
      {
        method: "POST",
        path: "/api/v1/vms/{name}/checkpoints",
        title: "创建 / 恢复 / 删除快照",
        description:
          "创建可在运行中执行；恢复和删除需要虚拟机关机（恢复会丢弃创建快照后的磁盘改动）。",
        params: [
          { name: "name", type: "string（路径）", required: "是", description: "虚拟机名称" },
        ],
        body: [
          {
            name: "action",
            type: "string",
            required: "是",
            description: "create 创建 | restore 恢复 | delete 删除",
          },
          { name: "name", type: "string", required: "是", description: "快照名称" },
          {
            name: "description",
            type: "string",
            required: "否",
            description: "快照说明，仅在创建时使用",
          },
        ],
        response: `202 Accepted，返回 queued 状态的任务对象`,
        example: `curl -X POST http://127.0.0.1:17890/api/v1/vms/win11/checkpoints \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{"action":"create","name":"clean","description":"装好系统后"}'`,
      },
      {
        method: "GET",
        path: "/api/v1/vms/{name}/console/check",
        title: "远程桌面预检",
        description:
          "检查虚拟机是否可连接远程桌面，返回其 RDP 地址。关机或没有 IP 时返回 409 和可读原因。",
        params: [
          { name: "name", type: "string（路径）", required: "是", description: "虚拟机名称" },
          {
            name: "network",
            type: "string（查询）",
            required: "否",
            description: "多网卡时按虚拟交换机筛选网卡",
          },
        ],
        response: `{"address":"192.168.100.20:3389","port":3389}`,
      },
      {
        method: "GET",
        path: "/api/v1/vms/{name}/console",
        title: "浏览器远程桌面（WebSocket）",
        description:
          "WebSocket 端点，承载 RDCleanPath 握手与 TLS 之后的 RDP 字节流。中转由本服务直连虚拟机 3389，不需要另配端口转发。需要 write 及以上权限。",
        params: [
          { name: "name", type: "string（路径）", required: "是", description: "虚拟机名称" },
          {
            name: "network",
            type: "string（查询）",
            required: "否",
            description: "多网卡时按虚拟交换机筛选网卡",
          },
        ],
        response: `协议为 WebSocket 二进制帧，不是普通 JSON`,
      },

    ],
  },
  {
    title: "虚拟机模板",
    description: "把一套建机参数存成模板，按数量批量创建。",
    endpoints: [
      {
        method: "GET",
        path: "/api/v1/templates",
        title: "模板列表",
        description: "返回全部模板，包含建机参数。",
        response: `{"items":[{"id":"tpl-...","name":"Windows 11 开发机","kind":"create","create":{...}}]}`,
      },
      {
        method: "POST",
        path: "/api/v1/templates",
        title: "新增或更新模板",
        description: "带 id 为更新，不带 id 为新增。kind=create 用 create 字段，kind=clone 用 clone 字段。",
        body: [
          { name: "name", type: "string", required: "是", description: "模板名称" },
          { name: "kind", type: "string", required: "是", description: "create 空硬盘新建 | clone 差异磁盘克隆" },
          { name: "create", type: "object", required: "否", description: "kind=create 时的建机参数，字段同新建接口" },
          { name: "clone", type: "object", required: "否", description: "kind=clone 时指定 sourceName 与 diskMode" },
        ],
        response: `200 OK，返回保存后的模板（含生成的 id）`,
      },
      {
        method: "DELETE",
        path: "/api/v1/templates/{id}",
        title: "删除模板",
        description: "只删除模板本身，不影响已用它创建的虚拟机。",
        response: `204 No Content`,
      },
      {
        method: "POST",
        path: "/api/v1/templates/{id}/deploy",
        title: "批量创建",
        description: "按模板创建 N 台虚拟机，每台一个并行任务。部分失败不影响其他条目。",
        body: [
          { name: "count", type: "number", required: "是", description: "数量，1-50" },
          { name: "namePrefix", type: "string", required: "是", description: "名称前缀，生成 web-001、web-002" },
          { name: "directory", type: "string", required: "否", description: "覆盖模板的存储目录" },
          { name: "memoryStartupMB", type: "number", required: "否", description: "覆盖启动内存，0 表示沿用模板" },
          { name: "cpuCount", type: "number", required: "否", description: "覆盖 CPU 核数，0 表示沿用模板" },
        ],
        response: `202 Accepted：{"total":3,"tasks":[{"taskId","name"}],"errors":[{"name","reason"}]}`,
        example: `curl -X POST http://127.0.0.1:17890/api/v1/templates/tpl-abc/deploy \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{"count":3,"namePrefix":"web"}'`,
      },
    ],
  },
  {
    title: "租期与自动回收",
    description:
      "对接付费平台的核心能力：开通即设置到期时间，到期自动关机，宽容期结束后可自动删除虚拟机及其虚拟硬盘。",
    endpoints: [
      {
        method: "POST",
        path: "/api/v1/provision",
        title: "一键开通",
        description:
          "一次调用完成建机 + 设置租期，返回 202 与任务 ID。write 权限即可调用。",
        body: [
          { name: "templateId", type: "string", required: "是", description: "使用的模板 ID" },
          { name: "name", type: "string", required: "是", description: "虚拟机名称，全局唯一" },
          { name: "days", type: "number", required: "是", description: "租期天数，1-3650" },
          { name: "graceDays", type: "number", required: "否", description: "宽容期天数，默认 0" },
          { name: "autoDelete", type: "boolean", required: "否", description: "宽容期结束是否删除虚拟机与磁盘，默认 false" },
          { name: "start", type: "boolean", required: "否", description: "创建完成后是否自动启动" },
          { name: "directory", type: "string", required: "否", description: "覆盖模板的存储目录" },
          { name: "memoryStartupMB", type: "number", required: "否", description: "覆盖启动内存" },
          { name: "cpuCount", type: "number", required: "否", description: "覆盖 CPU 核数" },
          { name: "externalId", type: "string", required: "否", description: "外部订单号，便于对账" },
          { name: "note", type: "string", required: "否", description: "备注" },
        ],
        response: `202 Accepted：{"taskId","vmName","lease":{...},"startTaskId","warning"}`,
        example: `curl -X POST http://127.0.0.1:17890/api/v1/provision \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{"templateId":"tpl-abc","name":"web-001","days":30,"graceDays":3,"autoDelete":true,"start":true}'`,
      },
      {
        method: "GET",
        path: "/api/v1/leases",
        title: "租期列表",
        description:
          "status 按当前时间实时推导：active → grace（已关机）→ reclaiming（提交删除）→ reclaimed（已删除）。health 非空表示巡检整体不可用。",
        response: `200 OK：{"items":[{"id","vmName","expiresAt","graceDays","autoDelete","status",...}],"health":""}`,
      },
      {
        method: "POST",
        path: "/api/v1/leases",
        title: "新增或更新租期",
        description: "同一台虚拟机只保留一条记录，重复保存视为更新。需要管理员权限。",
        body: [
          { name: "vmName", type: "string", required: "是", description: "虚拟机名称" },
          { name: "expiresAt", type: "string", required: "是", description: "到期时间，RFC3339，例如 2026-12-31T23:59:59+08:00" },
          { name: "graceDays", type: "number", required: "否", description: "宽容期天数，0-365" },
          { name: "autoDelete", type: "boolean", required: "否", description: "宽容期结束是否自动删除" },
          { name: "externalId", type: "string", required: "否", description: "外部订单号" },
          { name: "note", type: "string", required: "否", description: "备注" },
        ],
        response: `200 OK：租期记录`,
        example: `curl -X POST http://127.0.0.1:17890/api/v1/leases \
  -H "Authorization: Bearer <token>" \
  -H "Content-Type: application/json" \
  -d '{"vmName":"web-001","expiresAt":"2027-01-31T23:59:59+08:00","graceDays":3,"autoDelete":true}'`,
      },
      {
        method: "POST",
        path: "/api/v1/leases/{id}/renew",
        title: "续费",
        description: "按天数延长。已过期的记录从现在开始计算，不会续完仍然过期。需要管理员权限。",
        body: [{ name: "days", type: "number", required: "是", description: "延长天数，1-3650" }],
        response: `200 OK：更新后的租期记录`,
      },
      {
        method: "DELETE",
        path: "/api/v1/leases/{id}",
        title: "停止自动管理",
        description: "只删除租期记录，不会删除虚拟机。需要管理员权限。",
        response: `204 No Content`,
      },
      {
        method: "GET",
        path: "/api/v1/vms/{name}/lease",
        title: "按虚拟机查询租期",
        description: "没有设置租期时返回 404。",
        response: `200 OK：租期记录 / 404 未设置`,
      },
    ],
  },
  {
    title: "资源指标",
    description: "后台每 5 秒采样一次，每台保留最近 10 分钟历史。",
    endpoints: [
      {
        method: "GET",
        path: "/api/v1/metrics",
        title: "所有虚拟机最新采样",
        description: "按虚拟机名索引，只返回最新一个采样点。",
        response: `{"updatedAt":"2026-12-06T10:00:00Z","error":"","items":{"win11":{"cpuUsagePercent":12.5,"memoryAssignedMB":4096,...}}}`,
      },
      {
        method: "GET",
        path: "/api/v1/vms/{name}/metrics",
        title: "单机历史采样",
        description: "返回按时间升序的采样数组，用于画趋势图。Hyper-V 不可用时 error 给出可读原因，samples 为空。",
        params: [
          { name: "name", type: "string（路径）", required: "是", description: "虚拟机名称" },
        ],
        response: `{"name":"win11","updatedAt":"...","samples":[{"timestamp":"...","cpuUsagePercent":12.5,...}]}`,
      },
    ],
  },

  {
    title: "异步任务：新建 / 克隆 / 编辑 / 删除",
    description:
      "所有写操作进入任务队列，返回 202 与任务对象。不同虚拟机的任务并行执行，同一虚拟机内串行；用任务 ID 轮询进度。",
    endpoints: [
      {
        method: "POST",
        path: "/api/v1/vms",
        title: "新建虚拟机",
        description:
          "从空硬盘、差异磁盘或完整复制创建虚拟机。任务会先创建虚拟硬盘，再创建虚拟机并应用硬件配置。",
        body: [
          { name: "name", type: "string", required: "是", description: "新虚拟机名称，不能包含 \\ / : * ? \" < > |" },
          { name: "generation", type: "number", required: "是", description: "代数：1（BIOS）或 2（UEFI）" },
          { name: "directory", type: "string", required: "是", description: "存储根目录，例如 D:\\VMs（绝对路径）" },
          {
            name: "memory",
            type: "object",
            required: "是",
            description:
              "内存配置：startupMB 启动内存、dynamic 是否动态内存、minimumMB 最小值、maximumMB 最大值（单位 MB）",
          },
          { name: "cpuCount", type: "number", required: "是", description: "虚拟处理器数量，1-128" },
          { name: "switchName", type: "string", required: "否", description: "虚拟交换机名称；空字符串表示不连接" },
          { name: "bandwidthMbps", type: "number", required: "否", description: "网卡带宽上限（Mbps），0 表示不限，默认 100" },
          {
            name: "diskMode",
            type: "string",
            required: "是",
            description: "new 新建空硬盘 | differencing 差异磁盘 | copy 完整复制",
          },
          { name: "imagePath", type: "string", required: "条件", description: "diskMode 为 differencing / copy 时必填，虚拟硬盘路径（.vhdx/.vhd）" },
          { name: "diskSizeGB", type: "number", required: "条件", description: "diskMode 为 new 时必填，空硬盘大小（GB）" },
          { name: "diskType", type: "string", required: "否", description: "dynamic 动态扩展（默认，按需占用） | fixed 固定大小（立即占用完整大小）" },
          { name: "diskDirectory", type: "string", required: "否", description: "虚拟硬盘单独存放目录；留空时放在虚拟机目录下的 Virtual Hard Disks" },
          { name: "isoPath", type: "string", required: "否", description: "安装 ISO 路径；填写后会自动挂载并设置光驱优先启动" },
          { name: "disableCheckpoints", type: "boolean", required: "否", description: "是否禁用检查点，默认 true" },
          { name: "nestedVirtualization", type: "boolean", required: "否", description: "是否开启嵌套虚拟化；开启后自动启用网卡 MAC 地址欺骗" },
        ],
        response: `202 Accepted`,
        example: `curl -X POST http://127.0.0.1:17890/api/v1/vms \\
  -H "Authorization: Bearer <token>" \\
  -H "Content-Type: application/json" \\
  -d '{
    "name": "win11-test",
    "generation": 2,
    "directory": "D:\\\\VMs",
    "memory": {"startupMB":4096,"dynamic":false,"minimumMB":1024,"maximumMB":8192},
    "cpuCount": 4,
    "switchName": "Default Switch",
    "bandwidthMbps": 100,
    "diskMode": "differencing",
    "imagePath": "D:\\\\Images\\\\win11.vhdx",
    "diskSizeGB": 60,
    "diskType": "dynamic",
    "diskDirectory": "",
    "isoPath": "",
    "disableCheckpoints": true,
    "nestedVirtualization": false
  }'`,
      },
      {
        method: "POST",
        path: "/api/v1/vms/{name}/clone",
        title: "克隆虚拟机",
        description:
          "克隆源虚拟机并应用内存/CPU/网络/带宽。diskMode=copy 使用导出/导入生成独立磁盘；diskMode=differencing 使用差异磁盘，速度快、占用小，但依赖源盘。",
        params: [
          { name: "name", type: "string（路径）", required: "是", description: "源虚拟机名称" },
        ],
        body: [
          { name: "newName", type: "string", required: "是", description: "新虚拟机名称" },
          { name: "targetDirectory", type: "string", required: "是", description: "存放根目录，最终目录为 targetDirectory\\newName" },
          { name: "stopSourceIfRunning", type: "boolean", required: "否", description: "源机运行中时是否自动关机；默认 false，未开启时会拒绝执行" },
          { name: "memory", type: "object", required: "是", description: "新机内存配置，字段同新建" },
          { name: "cpuCount", type: "number", required: "是", description: "新机 CPU 核数" },
          { name: "switchName", type: "string", required: "否", description: "新交换机名称；空字符串表示保持源机网络" },
          { name: "bandwidthMbps", type: "number", required: "否", description: "新机带宽上限，0 表示不限" },
          { name: "diskMode", type: "string", required: "否", description: "copy 完整复制（默认） | differencing 差异磁盘（省空间，依赖源盘）" },
          { name: "exportDirectory", type: "string", required: "否", description: "完整复制时使用的临时导出目录；留空使用目标主机临时目录" },
          { name: "nestedVirtualization", type: "boolean", required: "否", description: "是否开启嵌套虚拟化；开启后自动启用网卡 MAC 地址欺骗" },
        ],
        example: `curl -X POST http://127.0.0.1:17890/api/v1/vms/win11/clone \\
  -H "Authorization: Bearer <token>" \\
  -H "Content-Type: application/json" \\
  -d '{"newName":"win11-clone","targetDirectory":"D:\\\\VMs",
       "stopSourceIfRunning":true,
       "memory":{"startupMB":4096,"dynamic":false,"minimumMB":1024,"maximumMB":8192},
       "cpuCount":4,"switchName":"","bandwidthMbps":100}'`,
      },
      {
        method: "PATCH",
        path: "/api/v1/vms/{name}",
        title: "编辑虚拟机",
        description:
          "修改指定字段，未提供（或为 null）的字段保持原值。重命名会改变后续接口使用的名称。",
        params: [{ name: "name", type: "string（路径）", required: "是", description: "当前虚拟机名称" }],
        body: [
          { name: "newName", type: "string", required: "否", description: "新名称" },
          { name: "memory", type: "object | null", required: "否", description: "新的内存配置" },
          { name: "cpuCount", type: "number | null", required: "否", description: "新的 CPU 核数" },
          { name: "switchName", type: "string | null", required: "否", description: "新的虚拟交换机名称" },
          { name: "bandwidthMbps", type: "number | null", required: "否", description: "新的带宽上限（Mbps）" },
          { name: "checkpointsEnabled", type: "boolean | null", required: "否", description: "是否启用检查点" },
          { name: "nestedVirtualization", type: "boolean | null", required: "否", description: "是否开启嵌套虚拟化" },
          {
            name: "disks",
            type: "array | null",
            required: "否",
            description:
              "调整虚拟硬盘容量。元素字段：path 硬盘路径、sizeBytes 新容量（字节）、allowShrink 是否允许缩小",
          },
          { name: "stopVMForDiskResize", type: "boolean", required: "否", description: "调整硬盘前是否自动关闭虚拟机，默认 false" },
        ],
        example: `curl -X PATCH http://127.0.0.1:17890/api/v1/vms/win11 \\
  -H "Authorization: Bearer <token>" \\
  -H "Content-Type: application/json" \\
  -d '{"cpuCount":8,"bandwidthMbps":200}'`,
      },
      {
        method: "DELETE",
        path: "/api/v1/vms/{name}",
        title: "删除虚拟机",
        description:
          "删除虚拟机配置。默认只删除虚拟机，不删除磁盘文件；需同时删除文件时设置 deleteFiles=true。运行中的虚拟机会先强制关机。",
        params: [
          { name: "name", type: "string（路径）", required: "是", description: "虚拟机名称" },
          { name: "deleteFiles", type: "boolean（查询参数）", required: "否", description: "true 时同时删除虚拟机目录，默认 false" },
        ],
        example: `curl -X DELETE "http://127.0.0.1:17890/api/v1/vms/win11?deleteFiles=false" \\
  -H "Authorization: Bearer <token>"`,
      },
    ],
  },
  {
    title: "任务队列",
    description:
      "提交类接口返回的任务都有唯一 ID。轮询 GET /tasks/{id}，读取 status / progress / step / logs 判断进度。",
    endpoints: [
      {
        method: "GET",
        path: "/api/v1/tasks",
        title: "任务列表",
        description: "返回最近的任务，新的在前。可以用 limit 限制数量（默认 100，最大 200）。",
        params: [{ name: "limit", type: "number（查询参数）", required: "否", description: "返回数量，默认 100" }],
        response: `{"items":[{"id":"T20261126153001A1B2","kind":"clone","status":"running","progress":55,...}]}`,
      },
      {
        method: "GET",
        path: "/api/v1/tasks/{id}",
        title: "任务详情",
        description:
          "按任务 ID 查询状态、进度、当前步骤与日志。status 取值：queued / running / succeeded / failed / canceled。",
        params: [{ name: "id", type: "string（路径）", required: "是", description: "任务 ID" }],
        response: `{"id":"T20261126153001A1B2","status":"running","progress":55,"step":"导入新虚拟机并重命名","logs":[{"time":"...","level":"info","message":"..."}]}`,
      },
      {
        method: "POST",
        path: "/api/v1/tasks/{id}/cancel",
        title: "取消任务",
        description:
          "排队中的任务会立即取消；运行中的任务会请求终止当前 PowerShell 操作，已产生的部分文件可能需要手动清理。",
        params: [{ name: "id", type: "string（路径）", required: "是", description: "任务 ID" }],
      },
    ],
  },
];

const baseURL = computed(() => app.apiBaseURL || "http://127.0.0.1:17890");
const token = computed(() => app.settings?.apiKeys?.[0]?.token || "<token>");

const taskFields: ApiParam[] = [
  { name: "id", type: "string", description: "任务 ID，用于后续查询" },
  { name: "kind", type: "string", description: "clone | create | edit | delete | power" },
  { name: "hostID", type: "string", description: "固定为 local（应用只管理本机）" },
  { name: "target", type: "string", description: "目标虚拟机名称" },
  { name: "status", type: "string", description: "queued | running | succeeded | failed | canceled" },
  { name: "progress", type: "number", description: "进度百分比 0-100" },
  { name: "step", type: "string", description: "当前步骤描述" },
  { name: "error", type: "string", description: "失败原因（仅失败时）" },
  { name: "logs", type: "array", description: "执行日志，包含 time / level / message" },
];

async function copyText(value: string) {
  if (await clipboardCopy(value)) {
    message.success("已复制");
  } else {
    message.warning("无法访问剪贴板，请手动复制");
  }
}

const aiPrompt = computed(() => `# Hyper-V 虚拟机管理助手 API 技能包

你是负责通过 API 管理 Hyper-V 虚拟机的 AI 助手。

## 连接信息
Base URL: ${baseURL.value}
认证头: Authorization: Bearer <API_KEY>
Content-Type: application/json

## 规则
1. 应用只管理运行它的这一台 Windows 主机，所有接口都作用于本机，不需要也不支持 hostId。
2. 新建、克隆、编辑、删除、电源操作都是异步任务，返回 202 和 task.id；用 GET /api/v1/tasks/{id} 轮询，status 为 queued/running/succeeded/failed/canceled。
3. 目录、镜像、ISO 必须使用本机上的绝对路径。
4. 电源 action：start | stop | turnoff | save | pause | resume | restart。
5. 删除虚拟机默认只删除配置；需要同时删除文件时传 deleteFiles=true。
6. API Key 权限：read 只能查询；write 可以提交任务；admin 还可以修改设置和 API Key。

## 常用接口
- GET /api/v1/health
- GET /api/v1/bootstrap
- GET /api/v1/host
- GET /api/v1/capabilities
- GET /api/v1/capacity
- GET /api/v1/vms?summary=1              轻量列表（轮询/自动刷新用）
- GET /api/v1/vms/{name}
- POST /api/v1/vms                      新建虚拟机
- POST /api/v1/vms/{name}/clone
- PATCH /api/v1/vms/{name}
- DELETE /api/v1/vms/{name}?deleteFiles=false
- POST /api/v1/vms/{name}/power          {"action":"start"}
- GET /api/v1/tasks?limit=100
- GET /api/v1/tasks/{id}
- POST /api/v1/tasks/{id}/cancel
- GET /api/v1/tasks/stats
- GET /api/v1/switches
- GET /api/v1/nat
- GET /api/v1/portforwards
- POST /api/v1/portforwards/reconcile
- GET /api/v1/tunnel

## 新建虚拟机示例
POST /api/v1/vms
{
  "name": "win11-test",
  "generation": 2,
  "directory": "D:\\VMs",
  "memory": {"startupMB":4096,"dynamic":false,"minimumMB":1024,"maximumMB":8192},
  "cpuCount": 4,
  "switchName": "Default Switch",
  "bandwidthMbps": 100,
  "diskMode": "differencing",
  "imagePath": "D:\\Images\\win11.vhdx",
  "diskSizeGB": 60,
  "isoPath": "D:\\Images\\win11.iso",
  "disableCheckpoints": true
}

## 推荐工作流
1. GET /vms?summary=1 确认名称不冲突，并读取网络与磁盘信息。
2. 需要时 GET /capabilities 确认宿主机支持嵌套虚拟化、TPM 等高级配置。
3. POST /vms 或 /vms/{name}/clone 提交任务。
4. 轮询 GET /tasks/{id}，直到 succeeded 或 failed；失败时读取 error 与 logs。
`);

function downloadSkillPack() {
  const blob = new Blob([aiPrompt.value], { type: "text/markdown;charset=utf-8" });
  const url = URL.createObjectURL(blob);
  const link = document.createElement("a");
  link.href = url;
  link.download = "hyperv-vm-api-skill.md";
  document.body.appendChild(link);
  link.click();
  link.remove();
  URL.revokeObjectURL(url);
  message.success("技能包已下载");
}
</script>

<template>
  <PageHeader
    title="API 文档"
    subtitle="供自动化脚本、业务系统对接的完整 HTTP API 说明"
  >
    <n-tag
      size="small"
      :type="app.api?.running ? 'success' : 'default'"
      :bordered="false"
    >
      {{ app.api?.running ? "API 运行中" : "API 未运行" }}
    </n-tag>
    <n-button size="small" @click="copyText(baseURL)">
      <template #icon>
        <n-icon :component="CopyOutline" />
      </template>
      复制 Base URL
    </n-button>
  </PageHeader>

  <div class="panel ai-panel">
    <div class="panel-header">
      <div>
        <div class="card-title">AI 快速接入</div>
        <div class="card-subtitle">把提示词直接粘贴给其他 AI，或下载技能包作为项目上下文</div>
      </div>
      <div class="spacer"></div>
      <n-button size="small" @click="copyText(aiPrompt)">
        <template #icon>
          <n-icon :component="CopyOutline" />
        </template>
        复制提示词
      </n-button>
      <n-button size="small" type="primary" ghost @click="downloadSkillPack">
        下载技能包
      </n-button>
    </div>
    <pre class="code-block ai-prompt">{{ aiPrompt }}</pre>
    <div class="form-hint" style="margin-top: 8px">
      也可以直接访问
      <span class="mono-text">{{ baseURL }}/api/v1/skill.md</span>
      获取同一份技能包。
    </div>
  </div>

  <div class="api-overview panel">
    <div class="overview-grid">
      <div>
        <div class="info-item-label">Base URL</div>
        <div class="info-item-value mono-text">{{ baseURL }}</div>
      </div>
      <div>
        <div class="info-item-label">认证</div>
        <div class="info-item-value">
          <span class="mono-text">Authorization: Bearer &lt;token&gt;</span>
        </div>
      </div>
      <div>
        <div class="info-item-label">Content-Type</div>
        <div class="info-item-value mono-text">application/json</div>
      </div>
      <div>
        <div class="info-item-label">任务模式</div>
        <div class="info-item-value">提交返回 202 + 任务 ID，轮询任务获取进度</div>
      </div>
    </div>
    <div class="overview-actions">
      <n-button size="tiny" tertiary @click="router.push('/settings')">前往设置开启 API</n-button>
      <span class="form-hint">
        默认只监听 127.0.0.1:17890。需要公网访问时请配合反向代理、HTTPS 与强 Token。
      </span>
    </div>
  </div>

  <div class="panel api-summary">
    <div class="card-title">任务对象字段</div>
    <div class="api-table-wrap">
      <table class="api-table">
        <thead>
          <tr><th>字段</th><th>类型</th><th>说明</th></tr>
        </thead>
        <tbody>
          <tr v-for="field in taskFields" :key="field.name">
            <td class="mono-text">{{ field.name }}</td>
            <td class="cell-muted">{{ field.type }}</td>
            <td>{{ field.description }}</td>
          </tr>
        </tbody>
      </table>
    </div>
    <n-alert type="info" :show-icon="true" style="margin-top: 12px">
      所有写操作进入任务队列：不同虚拟机的任务并行执行（同时对 10 台关机，10 个任务一起跑），同一虚拟机的任务按提交顺序串行，避免配置互相踩踏。并发上限为 4 个任务，防止同时启动过多 PowerShell 进程。
      提交任务时如果同一目标已有未完成的同类任务，会返回 400。
    </n-alert>
    <n-alert type="info" :show-icon="true" style="margin-top: 12px">
      所有接口固定操作运行本应用的这台电脑，不需要先连接主机，也没有计算机切换或 hostId 参数。
      新建、克隆和编辑时，虚拟机目录、镜像与 ISO 必须填写本机上的绝对路径。
    </n-alert>
    <n-alert type="warning" :show-icon="true" style="margin-top: 10px">
      需要管理另一台 Hyper-V 主机时，请在那台主机上运行本应用，再通过它的网页控制台或 API 访问。
    </n-alert>
  </div>

  <div v-for="group in groups" :key="group.title" class="api-group">
    <div class="api-group-heading">
      <div class="api-group-title">{{ group.title }}</div>
      <div class="api-group-desc">{{ group.description }}</div>
    </div>

    <n-collapse>
      <n-collapse-item
        v-for="endpoint in group.endpoints"
        :key="endpoint.method + endpoint.path"
        :name="endpoint.method + endpoint.path"
      >
        <template #header>
          <div class="endpoint-header">
            <span class="method" :class="'method-' + endpoint.method.toLowerCase()">
              {{ endpoint.method }}
            </span>
            <span class="endpoint-path mono-text">{{ endpoint.path }}</span>
            <span class="endpoint-title">{{ endpoint.title }}</span>
          </div>
        </template>

        <div class="endpoint-description">{{ endpoint.description }}</div>

        <div v-if="endpoint.params && endpoint.params.length > 0" class="api-section">
          <div class="api-section-title">路径 / 查询参数</div>
          <div class="api-table-wrap">
            <table class="api-table">
              <thead>
                <tr><th>参数</th><th>类型</th><th>必填</th><th>说明</th></tr>
              </thead>
              <tbody>
                <tr v-for="param in endpoint.params" :key="param.name">
                  <td class="mono-text">{{ param.name }}</td>
                  <td class="cell-muted">{{ param.type }}</td>
                  <td class="cell-muted">{{ param.required || "否" }}</td>
                  <td>{{ param.description }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>

        <div v-if="endpoint.body && endpoint.body.length > 0" class="api-section">
          <div class="api-section-title">请求体</div>
          <div class="api-table-wrap">
            <table class="api-table">
              <thead>
                <tr><th>字段</th><th>类型</th><th>必填</th><th>说明</th></tr>
              </thead>
              <tbody>
                <tr v-for="param in endpoint.body" :key="param.name">
                  <td class="mono-text">{{ param.name }}</td>
                  <td class="cell-muted">{{ param.type }}</td>
                  <td class="cell-muted">{{ param.required || "否" }}</td>
                  <td>{{ param.description }}</td>
                </tr>
              </tbody>
            </table>
          </div>
        </div>

        <div v-if="endpoint.response" class="api-section">
          <div class="api-section-title">响应</div>
          <pre class="code-block">{{ endpoint.response }}</pre>
        </div>

        <div v-if="endpoint.example" class="api-section">
          <div class="api-section-title">示例</div>
          <pre class="code-block">{{ endpoint.example.replace("<token>", token) }}</pre>
        </div>
      </n-collapse-item>
    </n-collapse>
  </div>

  <div class="panel">
    <div class="card-title">完整示例：克隆并轮询进度</div>
    <pre class="code-block"># 1. 提交克隆任务
curl -X POST "{{ baseURL }}/api/v1/vms/win11/clone" \
  -H "Authorization: Bearer {{ token }}" \
  -H "Content-Type: application/json" \
  -d '{"newName":"win11-clone","targetDirectory":"D:\\VMs",
       "stopSourceIfRunning":true,
       "memory":{"startupMB":4096,"dynamic":false,"minimumMB":1024,"maximumMB":8192},
       "cpuCount":4,"switchName":"","bandwidthMbps":100}'

# 2. 返回 202，记录任务 ID
# {"id":"T20261126153001A1B2","status":"queued","progress":0,...}

# 3. 轮询任务状态
curl -H "Authorization: Bearer {{ token }}" \
  "{{ baseURL }}/api/v1/tasks/T20261126153001A1B2"

# 4. 当 status 为 succeeded / failed / canceled 时结束轮询
# progress: 0-100；step: 当前步骤；logs: 详细日志</pre>

    <div class="card-title" style="margin-top: 16px">PowerShell 调用示例</div>
    <pre class="code-block">$headers = @{
  Authorization = "Bearer {{ token }}"
  "Content-Type" = "application/json"
}

$body = @{
  newName = "win11-clone"
  targetDirectory = "D:\VMs"
  stopSourceIfRunning = $true
  memory = @{ startupMB = 4096; dynamic = $false; minimumMB = 1024; maximumMB = 8192 }
  cpuCount = 4
  switchName = ""
  bandwidthMbps = 100
} | ConvertTo-Json -Depth 6

$task = Invoke-RestMethod -Method Post -Uri "{{ baseURL }}/api/v1/vms/win11/clone" -Headers $headers -Body $body
do {
  Start-Sleep -Seconds 2
  $task = Invoke-RestMethod -Uri "{{ baseURL }}/api/v1/tasks/$($task.id)" -Headers $headers
  Write-Host "$($task.status) $($task.progress)% $($task.step)"
} while ($task.status -in @("queued", "running"))</pre>
  </div>
</template>

<style scoped>
.api-overview {
  margin-bottom: 14px;
}

.overview-grid {
  display: grid;
  grid-template-columns: repeat(4, minmax(0, 1fr));
  gap: 14px 22px;
}

.overview-actions {
  display: flex;
  align-items: center;
  gap: 12px;
  margin-top: 14px;
  padding-top: 12px;
  border-top: 1px solid var(--border-soft);
}

.api-summary {
  margin-bottom: 20px;
}

.api-group {
  margin-bottom: 22px;
}

.api-group-heading {
  margin-bottom: 8px;
}

.api-group-title {
  font-size: 14px;
  font-weight: 600;
  color: var(--text-strong);
}

.api-group-desc {
  font-size: 12px;
  color: var(--muted);
  margin-top: 3px;
  line-height: 1.6;
}

.endpoint-header {
  display: flex;
  align-items: center;
  gap: 10px;
  min-width: 0;
}

.method {
  flex: 0 0 auto;
  display: inline-flex;
  align-items: center;
  height: 20px;
  padding: 0 7px;
  border-radius: 5px;
  font-size: 10.5px;
  font-weight: 600;
  letter-spacing: 0.4px;
  font-family: "Cascadia Code", "Consolas", monospace;
}

.method-get {
  background: var(--chip-blue-bg);
  color: var(--chip-blue-fg);
}

.method-post {
  background: var(--chip-green-bg);
  color: var(--chip-green-fg);
}

.method-patch {
  background: var(--chip-amber-bg);
  color: var(--chip-amber-fg);
}

.method-delete {
  background: var(--chip-red-bg);
  color: var(--chip-red-fg);
}

.endpoint-path {
  flex: 0 1 auto;
  color: var(--text-2);
  font-size: 12px;
  overflow: hidden;
  text-overflow: ellipsis;
  white-space: nowrap;
}

.endpoint-title {
  flex: 0 0 auto;
  color: var(--muted);
  font-size: 11.5px;
}

.endpoint-description {
  font-size: 12.5px;
  color: var(--text-3);
  line-height: 1.75;
  margin-bottom: 12px;
}

.api-section {
  margin-top: 12px;
}

.api-section-title {
  font-size: 11.5px;
  font-weight: 600;
  color: var(--text-3);
  margin-bottom: 6px;
}

.api-table-wrap {
  overflow-x: auto;
  border: 1px solid var(--border-soft);
  border-radius: 8px;
}

.api-table {
  width: 100%;
  border-collapse: collapse;
  font-size: 12px;
}

.api-table th {
  text-align: left;
  padding: 8px 10px;
  background: var(--panel-strong);
  color: var(--text-3);
  font-weight: 500;
  white-space: nowrap;
  border-bottom: 1px solid var(--border);
}

.api-table td {
  padding: 8px 10px;
  border-bottom: 1px solid var(--border-soft);
  color: var(--text-3);
  line-height: 1.6;
  vertical-align: top;
}

.api-table tr:last-child td {
  border-bottom: none;
}

.code-block {
  margin: 0;
  padding: 12px;
  border-radius: 8px;
  background: var(--code-bg);
  border: 1px solid var(--border);
  color: var(--text-3);
  font-family: "Cascadia Code", "Consolas", monospace;
  font-size: 11.5px;
  line-height: 1.7;
  overflow-x: auto;
  white-space: pre-wrap;
}

@media (max-width: 1200px) {
  .overview-grid {
    grid-template-columns: repeat(2, minmax(0, 1fr));
  }
}

.ai-panel {
  margin-bottom: 16px;
}

.ai-prompt {
  max-height: 300px;
  overflow-y: auto;
}
</style>
