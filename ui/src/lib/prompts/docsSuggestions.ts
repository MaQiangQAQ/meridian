/**
 * The questions offered on the empty Help page.
 *
 * These are the first thing a new user reads, so they do double duty: they
 * show that the agent answers questions about *this* server, and they name
 * features most people never find. Someone who does not know llama-swap can
 * run several models at once, or resolve one model ID to a different model per
 * request, will never think to ask -- so the list asks for them.
 *
 * Two rules for editing:
 *
 *   1. Every question must be answerable from `docs/kb/` or the running
 *      config. A suggestion the agent cannot answer teaches the reader that
 *      Help does not work, which is worse than offering nothing. The comment
 *      above each group names the article that answers it.
 *   2. Keep them short enough to read at a glance -- roughly two lines in the
 *      button at a narrow width.
 *   3. Add new questions at the end. Each one is shown with its position in
 *      this list ("#12."), so inserting in the middle renumbers everything
 *      after it and the number someone wrote down stops meaning what it did.
 */
export const DOCS_SUGGESTIONS: string[] = [
  // The running config, read through config__get_config.
  "llama-swap 还有哪些我尚未用到的功能？",
  "当前配置了哪些模型？",
  "哪些模型会常驻内存，各自占用多少资源？",

  // guides/routing/groups-and-matrix, guides/routing/profiles-and-selectors
  "如何让多个模型同时保持就绪状态？",
  "如何在不同的模型组合之间快速切换？",
  "能否用同一个模型名称按需路由到不同模型？",

  // guides/model-runtime/ttl-and-unloading, .../troubleshooting-model-wont-load
  "如何设置模型空闲五分钟后自动卸载？",
  "模型无法启动，应该如何排查？",

  // guides/connectivity/remote-peers, examples/peers-and-multi-host
  "如何调用另一台主机上的模型？",

  // guides/operations/startup-preloading-and-hooks
  "如何在启动时自动预加载常用模型？",

  // guides/routing/capacity-and-queues
  "单个模型最多能同时处理多少个请求？",

  // guides/api-integration/filters-and-request-rewriting
  "如何防止客户端覆盖模型的默认参数？",

  // guides/configuration/macros
  "如何避免为每个模型重复编写冗长的启动命令？",

  // guides/api-integration/api-keys-and-auth
  "如何避免在配置文件中明文存放 API 密钥？",

  // guides/model-runtime/capabilities-and-model-listings
  "如何向客户端声明模型支持图像或工具调用？",

  // guides/model-runtime/client-compatibility-and-loading-feedback
  "模型加载期间客户端报错，该如何解决？",

  // guides/operations/observability-storage-and-activity
  "排查问题时能否记录请求和响应内容？",

  // guides/api-integration/mcp-endpoint
  "如何将 MCP 客户端连接到此服务器？",

  // guides/operations/tailcat
  "如何从其他网络安全访问此服务器？",

  // guides/operations/container-security
  "如何在容器中更安全地运行 llama-swap？",

  // guides/model-runtime/writing-cmd
  "入门所需的最小模型配置是什么？",
  "模型已启动但没有响应，可能是什么原因？",
  "除了 llama-server，还能使用其他推理后端吗？",
  "如何在 llama-server 中启用工具调用？",
  "如何指定模型仅在特定 GPU 上运行？",
  "如何向上游后端发送不同的模型名称？",

  // guides/model-runtime/ttl-and-unloading
  "模型的自动卸载机制是如何工作的？",
  "如何彻底停止运行中的 Docker 模型容器？",
  "如何立即手动卸载一个模型？",
  "哪些模型适合始终保持常驻加载？",

  // guides/model-runtime/capabilities-and-model-listings,
  // guides/model-runtime/client-compatibility-and-loading-feedback
  "为什么模型标注支持工具却不执行调用？",
  "如何向客户端展示模型的别名或昵称？",
  "客户端如何显示模型正在加载中的状态？",

  // guides/model-runtime/troubleshooting-model-wont-load,
  // guides/connectivity/proxy-timeouts
  "如何确保 llama-swap 准确判断模型何时就绪？",
  "在哪里可以查看模型启动失败的原因？",
  "模型启动非常慢，是该调长超时还是另有原因？",

  // guides/routing/groups-and-matrix
  "如何规划可并行运行的模型分组？",
  "如何在切换对话模型时保持向量模型常驻？",
  "如何避免加载较慢的模型过早被卸载？",

  // guides/routing/capacity-and-queues
  "如何限制单个模型的并发请求数量？",
  "如何让对话请求优先于批处理任务执行？",

  // guides/routing/profiles-and-selectors
  "如何优先路由到已就绪的模型？",
  "如何在本地模型繁忙时才转用远端节点模型？",
  "如何在指定配置方案中隐藏某个模型？",

  // guides/connectivity/remote-peers, examples/peers-and-multi-host
  "如何区分来自不同节点的同名模型？",
  "如何为响应较慢的远端服务放宽超时时间？",
  "如何同时接入云端模型与本地模型？",

  // guides/connectivity/upstream-passthrough
  "如何防止静态网页文件请求触发模型启动？",

  // guides/api-integration/api-keys-and-auth
  "如何启用 API 密钥校验并实现无停机轮换？",
  "什么情况下需要借助反向代理进行访问控制？",

  // guides/api-integration/filters-and-request-rewriting
  "如何在不重新加载模型的情况下提供多套参数预设？",
  "如何剔除上游服务不支持的请求参数？",
  "模型名称解析与请求参数的生效顺序是什么？",

  // guides/api-integration/mcp-endpoint
  "如何将 MCP 客户端连接到 llama-swap 的帮助文档？",
  "有哪些 MCP 工具可以查看当前服务器的配置？",

  // guides/configuration/macros
  "如何在多个模型间复用相同的配置？",
  "如何通过环境变量避免在配置中写入敏感信息？",

  // guides/operations/startup-preloading-and-hooks
  "如何在 llama-swap 启动时自动加载模型？",
  "什么场景下适合配置启动钩子命令？",

  // guides/operations/observability-storage-and-activity
  "在哪里可以查看慢请求与模型活动记录？",
  "排查问题时如何保留更多历史记录？",

  // guides/operations/tailcat
  "如何限制哪些设备可通过 Tailcat 访问服务器？",
  "如何通过 Tailcat 连接到另一台服务器？",

];

/** How many suggestions the Help page shows at once. */
export const SUGGESTION_COUNT = 4;

/** One question, with the number it is shown under. */
export interface DocsSuggestion {
  /** Its position in the pool, from 1. Shown to the reader as "#12.". */
  number: number;
  question: string;
}

/**
 * The pool, numbered. The number is the question's place in the list, so it
 * names a specific topic rather than a slot on screen: four are shown at a
 * time, and "#12" is the same question every time it comes up.
 */
export const NUMBERED_SUGGESTIONS: DocsSuggestion[] = DOCS_SUGGESTIONS.map((question, index) => ({
  number: index + 1,
  question,
}));

/**
 * Draws suggestions at random, without repeats, in ascending order.
 *
 * The draw is what makes the list a tour: a reader who comes back, or clears
 * the chat, is shown a different corner of llama-swap rather than the same
 * four questions they already decided they did not need. The order is not part
 * of that -- four numbers going up read as a list, the same four shuffled read
 * as a mistake -- so the randomness picks which questions, not where they sit.
 */
export function pickSuggestions(
  count: number = SUGGESTION_COUNT,
  pool: DocsSuggestion[] = NUMBERED_SUGGESTIONS,
): DocsSuggestion[] {
  const shuffled = [...pool];
  // Fisher-Yates. Sorting by a random comparator is the tempting one-liner and
  // it is not a uniform shuffle.
  for (let i = shuffled.length - 1; i > 0; i--) {
    const j = Math.floor(Math.random() * (i + 1));
    [shuffled[i], shuffled[j]] = [shuffled[j], shuffled[i]];
  }
  return shuffled.slice(0, Math.max(0, count)).sort((a, b) => a.number - b.number);
}
