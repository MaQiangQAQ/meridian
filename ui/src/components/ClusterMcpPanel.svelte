<script lang="ts">
  import { onMount } from "svelte";
  import {
    Check,
    Copy,
    KeyRound,
    Loader2,
    PauseCircle,
    PlayCircle,
    Plus,
    RefreshCw,
    ShieldAlert,
    ShieldCheck,
    Trash2,
    X,
  } from "@lucide/svelte";
  import { apiUrl } from "../lib/apiPath";

  interface TargetInfo {
    id: string;
    label: string;
    tag: string;
    description: string;
  }

  interface KnownUser {
    login: string;
    display_name: string;
    is_owner: boolean;
  }

  interface PublicToken {
    id: string;
    tailscale_login: string;
    label: string;
    role: "viewer" | "operator" | "admin";
    allowed_hosts: string[];
    allowed_paths?: string[];
    enabled: boolean;
    token_prefix: string;
    created_at: string;
    created_by: string;
    last_used_at?: string;
    use_count: number;
  }

  interface AuditEntry {
    timestamp: string;
    login: string;
    node_name: string;
    role: string;
    token_id?: string;
    tool: string;
    host?: string;
    summary: string;
    decision: string;
    reason?: string;
    exit_code: number;
    duration_ms: number;
  }

  interface OverviewData {
    is_owner: boolean;
    frozen: boolean;
    endpoint: string;
    tokens?: PublicToken[];
    my_tokens?: PublicToken[];
    known_users?: KnownUser[];
    targets?: TargetInfo[];
    audit?: AuditEntry[];
    active_inflight?: number;
    user_login?: string;
  }

  let loading = $state(true);
  let errorMsg = $state("");
  let data = $state<OverviewData | null>(null);
  let busy = $state(false);
  let copiedKey = $state<string | null>(null);

  // Create-token modal state
  let createDialogEl: HTMLDialogElement | null = $state(null);
  let formLogin = $state("");
  let formLabel = $state("");
  let formRole = $state<"viewer" | "operator" | "admin">("viewer");
  let formHosts = $state<string[]>(["gpu-worker"]);
  let formPaths = $state("/srv/meridian");
  let createError = $state("");
  let creating = $state(false);
  let newlyIssued = $state<{ token: string; record: PublicToken } | null>(null);

  const roleLabels: Record<string, string> = {
    viewer: "只读巡检 (viewer)",
    operator: "受控运维 (operator)",
    admin: "管理员 (admin)",
  };

  function roleBadgeClass(role: string): string {
    if (role === "admin") return "border-rose-500/40 bg-rose-500/10 text-rose-500";
    if (role === "operator") return "border-amber-500/40 bg-amber-500/10 text-amber-500";
    return "border-sky-500/40 bg-sky-500/10 text-sky-500";
  }

  function decisionBadgeClass(d: string): string {
    if (d === "allow") return "border-emerald-500/40 bg-emerald-500/10 text-emerald-500";
    if (d === "deny") return "border-amber-500/40 bg-amber-500/10 text-amber-500";
    return "border-rose-500/40 bg-rose-500/10 text-rose-500";
  }

  function formatTime(iso?: string): string {
    if (!iso) return "—";
    try {
      return new Date(iso).toLocaleString("zh-CN", {
        month: "2-digit",
        day: "2-digit",
        hour: "2-digit",
        minute: "2-digit",
        second: "2-digit",
        hour12: false,
      });
    } catch {
      return iso;
    }
  }

  async function copyValue(key: string, value: string): Promise<void> {
    try {
      await navigator.clipboard.writeText(value);
      copiedKey = key;
      setTimeout(() => {
        if (copiedKey === key) copiedKey = null;
      }, 1800);
    } catch {
      // ignore clipboard error
    }
  }

  function buildClientConfigSnippet(endpoint: string, tokenPlaceholder: string): string {
    return JSON.stringify(
      {
        mcpServers: {
          "meridian-cluster": {
            serverUrl: endpoint,
            headers: {
              Authorization: `Bearer ${tokenPlaceholder}`,
            },
          },
        },
      },
      null,
      2,
    );
  }

  async function fetchOverview(): Promise<void> {
    loading = true;
    errorMsg = "";
    try {
      const res = await fetch(apiUrl("/api/cluster-mcp/admin/overview"), {
        credentials: "same-origin",
        cache: "no-store",
      });
      const json = await res.json();
      if (!res.ok) {
        errorMsg = json.error || "加载 MCP 授权信息失败";
        return;
      }
      data = json as OverviewData;
    } catch (err) {
      errorMsg = err instanceof Error ? err.message : "网络请求失败";
    } finally {
      loading = false;
    }
  }

  function openCreateDialog(): void {
    formLogin = "";
    formLabel = "";
    formRole = "viewer";
    formHosts = ["gpu-worker"];
    formPaths = "/srv/meridian";
    createError = "";
    newlyIssued = null;
    createDialogEl?.showModal();
  }

  function closeCreateDialog(): void {
    createDialogEl?.close();
  }

  function toggleHostSelection(hostId: string): void {
    if (formHosts.includes(hostId)) {
      formHosts = formHosts.filter((h) => h !== hostId);
    } else {
      formHosts = [...formHosts, hostId];
    }
  }

  function selectAllHosts(): void {
    formHosts = (data?.targets ?? []).map((t) => t.id);
  }

  async function handleCreateToken(e: SubmitEvent): Promise<void> {
    e.preventDefault();
    creating = true;
    createError = "";
    try {
      const paths = formPaths
        .split(/[\n,]/)
        .map((s) => s.trim())
        .filter(Boolean);
      const res = await fetch(apiUrl("/api/cluster-mcp/admin/tokens"), {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({
          tailscale_login: formLogin,
          label: formLabel,
          role: formRole,
          allowed_hosts: formHosts,
          allowed_paths: paths,
        }),
      });
      const json = await res.json();
      if (!res.ok) {
        createError = json.error || "签发令牌失败";
        return;
      }
      newlyIssued = { token: json.token, record: json.record };
      await fetchOverview();
    } catch (err) {
      createError = err instanceof Error ? err.message : "网络请求失败";
    } finally {
      creating = false;
    }
  }

  async function handleToggleToken(tok: PublicToken): Promise<void> {
    busy = true;
    try {
      await fetch(apiUrl("/api/cluster-mcp/admin/tokens/toggle"), {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ id: tok.id, enabled: !tok.enabled }),
      });
      await fetchOverview();
    } finally {
      busy = false;
    }
  }

  async function handleRevokeToken(tok: PublicToken): Promise<void> {
    if (!confirm(`确定永久吊销 ${tok.tailscale_login}（${tok.token_prefix}）的 MCP 令牌吗？`)) {
      return;
    }
    busy = true;
    try {
      await fetch(apiUrl("/api/cluster-mcp/admin/tokens/revoke"), {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ id: tok.id }),
      });
      await fetchOverview();
    } finally {
      busy = false;
    }
  }

  async function handleToggleFreeze(): Promise<void> {
    if (!data) return;
    busy = true;
    try {
      await fetch(apiUrl("/api/cluster-mcp/admin/freeze"), {
        method: "POST",
        credentials: "same-origin",
        headers: { "Content-Type": "application/json" },
        body: JSON.stringify({ frozen: !data.frozen }),
      });
      await fetchOverview();
    } finally {
      busy = false;
    }
  }

  onMount(() => {
    void fetchOverview();
  });
</script>

<div class="h-full overflow-auto p-3 sm:p-5">
  <div class="mx-auto max-w-6xl space-y-5">
    {#if loading && !data}
      <div class="flex items-center justify-center gap-2 py-16 text-sm text-muted-foreground">
        <Loader2 class="size-4 animate-spin" />
        <span>正在加载多用户 MCP 授权状态…</span>
      </div>
    {:else if errorMsg}
      <div role="alert" class="rounded-lg border border-destructive/40 bg-destructive/10 p-4 text-sm text-destructive">
        {errorMsg}
      </div>
    {:else if data}
      <!-- Header / Endpoint Summary Card -->
      <div class="rounded-xl border bg-card p-4 shadow-sm">
        <div class="flex flex-wrap items-start justify-between gap-3">
          <div class="min-w-0 space-y-1">
            <div class="flex flex-wrap items-center gap-2">
              <ShieldCheck class="size-5 text-emerald-500" />
              <h3 class="text-base font-semibold">多用户 Tailscale 受控集群 MCP</h3>
              {#if data.frozen}
                <span class="rounded-full border border-rose-500/40 bg-rose-500/10 px-2 py-0.5 text-xs font-medium text-rose-500">
                  已全局熔断
                </span>
              {:else}
                <span class="rounded-full border border-emerald-500/40 bg-emerald-500/10 px-2 py-0.5 text-xs font-medium text-emerald-500">
                  运行中
                </span>
              {/if}
            </div>
            <p class="text-xs text-muted-foreground">
              采用 <strong>Tailscale WhoIs 身份核验 + 个人专属令牌强绑定 + RBAC 角色隔离</strong>，协作者无需接触任何 SSH 私钥，受保护 GPU 与凭据目录提供代码层硬隔离。
            </p>
          </div>

          <div class="flex flex-wrap items-center gap-2">
            <button
              type="button"
              onclick={() => void fetchOverview()}
              disabled={loading || busy}
              class="inline-flex h-8 items-center gap-1.5 rounded-md border bg-background px-2.5 text-xs font-medium hover:bg-muted disabled:opacity-50"
            >
              <RefreshCw class="size-3.5 {loading ? 'animate-spin' : ''}" />
              刷新
            </button>
            {#if data.is_owner}
              <button
                type="button"
                onclick={() => void handleToggleFreeze()}
                disabled={busy}
                class="inline-flex h-8 items-center gap-1.5 rounded-md border px-2.5 text-xs font-medium disabled:opacity-50 {data.frozen
                  ? 'border-emerald-500/40 bg-emerald-500/10 text-emerald-600 hover:bg-emerald-500/20 dark:text-emerald-400'
                  : 'border-rose-500/40 bg-rose-500/10 text-rose-600 hover:bg-rose-500/20 dark:text-rose-400'}"
              >
                {#if data.frozen}
                  <PlayCircle class="size-3.5" />
                  解除熔断
                {:else}
                  <PauseCircle class="size-3.5" />
                  一键全局熔断
                {/if}
              </button>
              <button
                type="button"
                onclick={openCreateDialog}
                class="inline-flex h-8 items-center gap-1.5 rounded-md bg-primary px-3 text-xs font-medium text-primary-foreground hover:bg-primary/90"
              >
                <Plus class="size-3.5" />
                签发新令牌
              </button>
            {/if}
          </div>
        </div>

        <div class="mt-3 flex flex-wrap items-center gap-2 rounded-lg border bg-muted/40 px-3 py-2 text-xs">
          <span class="font-medium text-muted-foreground">Streamable HTTP 端点：</span>
          <code class="min-w-0 flex-1 truncate font-mono text-foreground">{data.endpoint}</code>
          <button
            type="button"
            onclick={() => void copyValue("endpoint", data!.endpoint)}
            class="inline-flex h-6 items-center gap-1 rounded border bg-background px-2 text-[11px] hover:bg-muted"
          >
            {#if copiedKey === "endpoint"}
              <Check class="size-3 text-emerald-500" />
              已复制
            {:else}
              <Copy class="size-3" />
              复制地址
            {/if}
          </button>
        </div>
      </div>

      {#if data.is_owner}
        <!-- Owner Token Governance Table -->
        <section class="rounded-xl border bg-card p-4 shadow-sm">
          <div class="mb-3 flex items-center justify-between">
            <h4 id="mcp-tokens-caption" class="text-sm font-semibold">已授权用户令牌（{data.tokens?.length ?? 0}）</h4>
            <span class="text-xs text-muted-foreground">令牌与 Tailscale 账号严格绑定，吊销即刻中断活跃调用</span>
          </div>

          {#if !data.tokens || data.tokens.length === 0}
            <div class="rounded-lg border border-dashed py-8 text-center text-xs text-muted-foreground">
              暂无已签发的 MCP 令牌。点击右上角「签发新令牌」为你自己或已分享的 Tailscale 协作者授权。
            </div>
          {:else}
            <div tabindex="0" role="region" aria-labelledby="mcp-tokens-caption" class="mcp-table-wrap">
              <table class="mcp-table tokens-table w-full text-left text-xs">
                <caption class="sr-only">已授权用户 MCP 令牌列表</caption>
                <thead>
                  <tr class="border-b bg-muted/50 text-muted-foreground">
                    <th scope="col" class="px-3 py-2 font-medium">Tailscale 账号</th>
                    <th scope="col" class="px-3 py-2 font-medium">备注 / 前缀</th>
                    <th scope="col" class="px-3 py-2 font-medium">角色</th>
                    <th scope="col" class="px-3 py-2 font-medium">授权主机</th>
                    <th scope="col" class="px-3 py-2 font-medium">调用统计</th>
                    <th scope="col" class="px-3 py-2 font-medium">状态</th>
                    <th scope="col" class="px-3 py-2 text-right font-medium">操作</th>
                  </tr>
                </thead>
                <tbody class="divide-y">
                  {#each data.tokens as tok (tok.id)}
                    <tr class="hover:bg-muted/20">
                      <th scope="row" class="px-3 py-2.5 font-mono font-medium text-foreground">
                        {tok.tailscale_login}
                      </th>
                      <td class="px-3 py-2.5">
                        <div class="font-medium text-foreground">{tok.label || "未命名"}</div>
                        <div class="font-mono text-[11px] text-muted-foreground">{tok.token_prefix}</div>
                      </td>
                      <td class="px-3 py-2.5">
                        <span class={`inline-flex rounded border px-1.5 py-0.5 text-[11px] font-medium ${roleBadgeClass(tok.role)}`}>
                          {roleLabels[tok.role] ?? tok.role}
                        </span>
                      </td>
                      <td class="px-3 py-2.5">
                        <div class="flex flex-wrap gap-1">
                          {#each tok.allowed_hosts as h (h)}
                            <span class="rounded border bg-muted/50 px-1.5 py-0.5 font-mono text-[10px]">{h}</span>
                          {/each}
                        </div>
                      </td>
                      <td class="px-3 py-2.5 text-muted-foreground tabular-nums">
                        <div>{tok.use_count} 次</div>
                        <div class="text-[11px]">{formatTime(tok.last_used_at)}</div>
                      </td>
                      <td class="px-3 py-2.5">
                        {#if tok.enabled}
                          <span class="text-emerald-500 font-medium">已启用</span>
                        {:else}
                          <span class="text-amber-500 font-medium">已冻结</span>
                        {/if}
                      </td>
                      <td class="px-3 py-2.5 text-right">
                        <div class="inline-flex items-center gap-1.5">
                          <button
                            type="button"
                            onclick={() => void handleToggleToken(tok)}
                            disabled={busy}
                            class="rounded border px-2 py-1 text-[11px] hover:bg-muted disabled:opacity-50"
                          >
                            {tok.enabled ? "冻结" : "恢复"}
                          </button>
                          <button
                            type="button"
                            onclick={() => void handleRevokeToken(tok)}
                            disabled={busy}
                            aria-label={`吊销 ${tok.tailscale_login}`}
                            class="inline-flex items-center gap-1 rounded border border-destructive/40 px-2 py-1 text-[11px] text-destructive hover:bg-destructive/10 disabled:opacity-50"
                          >
                            <Trash2 class="size-3" />
                            吊销
                          </button>
                        </div>
                      </td>
                    </tr>
                  {/each}
                </tbody>
              </table>
            </div>
          {/if}
        </section>

        <!-- Owner Audit Log Table -->
        <section class="rounded-xl border bg-card p-4 shadow-sm">
          <div class="mb-3 flex items-center justify-between">
            <h4 id="mcp-audit-caption" class="text-sm font-semibold">近期 MCP 审计日志（最近 {data.audit?.length ?? 0} 条）</h4>
            <span class="text-xs text-muted-foreground">所有放行、越权拦截与高危拒绝均落盘记录</span>
          </div>

          {#if !data.audit || data.audit.length === 0}
            <div class="rounded-lg border border-dashed py-6 text-center text-xs text-muted-foreground">
              暂无调用记录。
            </div>
          {:else}
            <div tabindex="0" role="region" aria-labelledby="mcp-audit-caption" class="mcp-table-wrap">
              <table class="mcp-table audit-table w-full text-left text-xs">
                <caption class="sr-only">MCP 工具调用审计日志</caption>
                <thead>
                  <tr class="border-b bg-muted/50 text-muted-foreground">
                    <th scope="col" class="px-3 py-2 font-medium">时间</th>
                    <th scope="col" class="px-3 py-2 font-medium">用户 / 设备</th>
                    <th scope="col" class="px-3 py-2 font-medium">工具 / 主机</th>
                    <th scope="col" class="px-3 py-2 font-medium">摘要</th>
                    <th scope="col" class="px-3 py-2 font-medium">判定 / 耗时</th>
                  </tr>
                </thead>
                <tbody class="divide-y">
                  {#each data.audit as item, idx (`${item.timestamp}-${idx}`)}
                    <tr class="hover:bg-muted/20">
                      <th scope="row" class="whitespace-nowrap px-3 py-2 font-mono text-[11px] font-normal text-muted-foreground">
                        {formatTime(item.timestamp)}
                      </th>
                      <td class="px-3 py-2">
                        <div class="font-mono text-[11px] text-foreground">{item.login}</div>
                        <div class="text-[10px] text-muted-foreground">{item.node_name} · {item.role}</div>
                      </td>
                      <td class="px-3 py-2 font-mono text-[11px]">
                        <div>{item.tool}</div>
                        {#if item.host}
                          <div class="text-[10px] text-muted-foreground">@{item.host}</div>
                        {/if}
                      </td>
                      <td class="max-w-xs truncate px-3 py-2 font-mono text-[11px] text-muted-foreground" title={item.summary}>
                        {item.summary}
                        {#if item.reason}
                          <div class="text-[10px] text-amber-500">{item.reason}</div>
                        {/if}
                      </td>
                      <td class="whitespace-nowrap px-3 py-2">
                        <span class={`inline-flex rounded border px-1.5 py-0.5 text-[10px] font-medium ${decisionBadgeClass(item.decision)}`}>
                          {item.decision}
                        </span>
                        <span class="ml-1 font-mono text-[10px] text-muted-foreground">
                          exit={item.exit_code} · {item.duration_ms}ms
                        </span>
                      </td>
                    </tr>
                  {/each}
                </tbody>
              </table>
            </div>
          {/if}
        </section>
      {:else}
        <!-- Shared Non-Owner Self View -->
        <section class="rounded-xl border bg-card p-4 shadow-sm space-y-4">
          <div class="flex items-center gap-2">
            <KeyRound class="size-4 text-primary" />
            <h4 class="text-sm font-semibold">我的 MCP 远程接入权限（{data.user_login}）</h4>
          </div>
          {#if !data.my_tokens || data.my_tokens.length === 0}
            <div class="rounded-lg border border-dashed p-5 text-xs text-muted-foreground">
              管理员尚未为你的 Tailscale 账号签发 MCP 令牌。请联系管理员在「集群终端 → MCP 远程授权」中为你生成个人专属令牌。
            </div>
          {:else}
            <div class="space-y-2">
              {#each data.my_tokens as tok (tok.id)}
                <div class="flex flex-wrap items-center justify-between gap-2 rounded-lg border bg-muted/20 p-3 text-xs">
                  <div class="space-y-1">
                    <div class="flex items-center gap-2">
                      <span class="font-medium">{tok.label || tok.token_prefix}</span>
                      <span class={`rounded border px-1.5 py-0.5 text-[10px] ${roleBadgeClass(tok.role)}`}>
                        {roleLabels[tok.role] ?? tok.role}
                      </span>
                      <span class={tok.enabled ? "text-emerald-500" : "text-amber-500"}>
                        {tok.enabled ? "有效" : "已冻结"}
                      </span>
                    </div>
                    <div class="text-muted-foreground">
                      授权主机：{tok.allowed_hosts.join(", ")} · 已调用 {tok.use_count} 次
                    </div>
                  </div>
                </div>
              {/each}
            </div>
            <div class="space-y-1.5">
              <div class="flex items-center justify-between text-xs">
                <span class="font-medium">客户端 MCP 配置模板（替换为你收到的个人令牌）</span>
                <button
                  type="button"
                  onclick={() => void copyValue("self-snippet", buildClientConfigSnippet(data!.endpoint, "<你的个人_MCP_TOKEN>"))}
                  class="inline-flex items-center gap-1 rounded border px-2 py-0.5 text-[11px] hover:bg-muted"
                >
                  {#if copiedKey === "self-snippet"}
                    <Check class="size-3 text-emerald-500" />
                    已复制
                  {:else}
                    <Copy class="size-3" />
                    复制配置
                  {/if}
                </button>
              </div>
              <pre class="overflow-x-auto rounded-lg border bg-muted/40 p-3 font-mono text-[11px]">{buildClientConfigSnippet(data.endpoint, "<你的个人_MCP_TOKEN>")}</pre>
            </div>
          {/if}
        </section>
      {/if}
    {/if}
  </div>
</div>

<!-- Native Modal Dialog for Issuing New Per-User MCP Token -->
<dialog
  bind:this={createDialogEl}
  aria-labelledby="issue-mcp-token-title"
  class="mcp-dialog m-auto w-full max-w-lg rounded-xl border bg-card p-0 text-card-foreground shadow-xl backdrop:bg-black/60"
>
  <div class="p-5">
    <div class="mb-4 flex items-center justify-between">
      <h1 id="issue-mcp-token-title" class="text-base font-semibold">
        {newlyIssued ? "令牌已签发（仅展示一次）" : "签发 Tailscale 专属 MCP 令牌"}
      </h1>
      <button
        type="button"
        onclick={closeCreateDialog}
        aria-label="关闭对话框"
        class="rounded p-1 text-muted-foreground hover:bg-muted hover:text-foreground"
      >
        <X class="size-4" />
      </button>
    </div>

    {#if newlyIssued}
      <div class="space-y-4">
        <div class="rounded-lg border border-amber-500/40 bg-amber-500/10 p-3 text-xs text-amber-600 dark:text-amber-400">
          <div class="flex items-center gap-1.5 font-medium">
            <ShieldAlert class="size-4 shrink-0" />
            请立即复制并保存，关闭窗口后将无法再次查看明文令牌！
          </div>
        </div>

        <div class="space-y-1.5">
          <span class="block text-xs font-medium">个人专属令牌（仅限 {newlyIssued.record.tailscale_login} 使用）</span>
          <div class="flex items-center gap-2 rounded-md border bg-muted/40 px-3 py-2">
            <code class="min-w-0 flex-1 break-all font-mono text-xs">{newlyIssued.token}</code>
            <button
              type="button"
              onclick={() => void copyValue("new-tok", newlyIssued!.token)}
              class="inline-flex h-7 shrink-0 items-center gap-1 rounded border bg-background px-2 text-xs hover:bg-muted"
            >
              {#if copiedKey === "new-tok"}
                <Check class="size-3.5 text-emerald-500" />
                已复制
              {:else}
                <Copy class="size-3.5" />
                复制
              {/if}
            </button>
          </div>
        </div>

        <div class="space-y-1.5">
          <div class="flex items-center justify-between text-xs">
            <span class="font-medium">一键接入配置（Antigravity / Claude Code / Cursor）</span>
            <button
              type="button"
              onclick={() => void copyValue("new-json", buildClientConfigSnippet(data!.endpoint, newlyIssued!.token))}
              class="inline-flex h-6 items-center gap-1 rounded border bg-background px-2 text-[11px] hover:bg-muted"
            >
              {#if copiedKey === "new-json"}
                <Check class="size-3 text-emerald-500" />
                已复制
              {:else}
                <Copy class="size-3" />
                复制 JSON
              {/if}
            </button>
          </div>
          <pre class="overflow-x-auto rounded-lg border bg-muted/40 p-3 font-mono text-[11px]">{buildClientConfigSnippet(data?.endpoint ?? "", newlyIssued.token)}</pre>
        </div>

        <div class="flex justify-end pt-1">
          <button
            type="button"
            onclick={closeCreateDialog}
            class="inline-flex h-9 items-center rounded-md bg-primary px-4 text-xs font-medium text-primary-foreground hover:bg-primary/90"
          >
            我已保存，关闭
          </button>
        </div>
      </div>
    {:else}
      <form onsubmit={handleCreateToken} class="space-y-4">
        {#if data?.known_users && data.known_users.length > 0}
          <div class="space-y-1.5">
            <span class="block text-xs font-medium text-muted-foreground">快速选择当前 Tailscale 已知用户：</span>
            <div class="flex flex-wrap gap-1.5">
              {#each data.known_users as u (u.login)}
                <button
                  type="button"
                  onclick={() => {
                    formLogin = u.login;
                    if (!formLabel) formLabel = u.display_name;
                    if (u.is_owner) {
                      formRole = "admin";
                      selectAllHosts();
                    }
                  }}
                  class="rounded-md border px-2 py-1 text-[11px] hover:bg-muted {formLogin === u.login
                    ? 'border-primary bg-primary/10 text-foreground font-medium'
                    : 'text-muted-foreground'}"
                >
                  {u.display_name}（{u.login}）{u.is_owner ? "·管理员" : ""}
                </button>
              {/each}
            </div>
          </div>
        {/if}

        <div class="grid gap-3 sm:grid-cols-2">
          <div class="space-y-1">
            <label for="mcp-ts-login" class="block text-xs font-medium">绑定 Tailscale 账号 *</label>
            <input
              id="mcp-ts-login"
              name="tailscale_login"
              type="email"
              spellcheck="false"
              required
              bind:value={formLogin}
              placeholder="user@example.com"
              class="flex h-9 w-full rounded-md border bg-background px-3 text-xs focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            />
          </div>
          <div class="space-y-1">
            <label for="mcp-ts-label" class="block text-xs font-medium">备注名称</label>
            <input
              id="mcp-ts-label"
              name="label"
              type="text"
              bind:value={formLabel}
              placeholder="如：小李笔记本"
              class="flex h-9 w-full rounded-md border bg-background px-3 text-xs focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            />
          </div>
        </div>

        <div class="space-y-1.5">
          <label for="mcp-role" class="block text-xs font-medium">权限角色 (RBAC)</label>
          <select
            id="mcp-role"
            bind:value={formRole}
            class="flex h-9 w-full rounded-md border bg-background px-3 text-xs focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
          >
            <option value="viewer">viewer（只读巡检：查 GPU、看日志、读授权目录、只读个人 tmux）</option>
            <option value="operator">operator（受控运维：只读 + 启停受管服务 + 授权目录内执行 + 个人隔离 tmux）</option>
            <option value="admin">admin（管理员：全白名单主机、完整执行与网页终端联动，建议仅限本人）</option>
          </select>
        </div>

        <div class="space-y-1.5">
          <div class="flex items-center justify-between">
            <span class="text-xs font-medium">授权可访问主机 *</span>
            <button type="button" onclick={selectAllHosts} class="text-[11px] text-primary hover:underline">
              全选
            </button>
          </div>
          <div class="grid grid-cols-2 gap-1.5 sm:grid-cols-3">
            {#each data?.targets ?? [] as t (t.id)}
              <label class="flex cursor-pointer items-center gap-1.5 rounded-md border px-2 py-1.5 text-xs hover:bg-muted/40">
                <input
                  type="checkbox"
                  checked={formHosts.includes(t.id)}
                  onchange={() => toggleHostSelection(t.id)}
                  class="size-3.5 accent-primary"
                />
                <span class="truncate">{t.label}</span>
              </label>
            {/each}
          </div>
        </div>

        {#if formRole !== "admin"}
          <div class="space-y-1">
            <label for="mcp-paths" class="block text-xs font-medium">允许目录白名单（逗号或换行分隔）</label>
            <input
              id="mcp-paths"
              type="text"
              bind:value={formPaths}
              placeholder="/srv/meridian"
              class="flex h-9 w-full rounded-md border bg-background px-3 font-mono text-xs focus-visible:outline-none focus-visible:ring-2 focus-visible:ring-ring"
            />
          </div>
        {/if}

        {#if createError}
          <div role="alert" class="rounded-md border border-destructive/40 bg-destructive/10 px-3 py-2 text-xs text-destructive">
            {createError}
          </div>
        {/if}

        <div class="flex justify-end gap-2 pt-1">
          <button
            type="button"
            onclick={closeCreateDialog}
            class="inline-flex h-9 items-center rounded-md border bg-background px-3 text-xs font-medium hover:bg-muted"
          >
            取消
          </button>
          <button
            type="submit"
            disabled={creating || !formLogin || formHosts.length === 0}
            class="inline-flex h-9 items-center gap-1.5 rounded-md bg-primary px-4 text-xs font-medium text-primary-foreground hover:bg-primary/90 disabled:opacity-50"
          >
            {#if creating}
              <Loader2 class="size-3.5 animate-spin" />
            {/if}
            生成专属令牌
          </button>
        </div>
      </form>
    {/if}
  </div>
</dialog>

<style>
  .mcp-table-wrap {
    overflow: auto;
    max-inline-size: 100%;
    max-block-size: min(460px, 60vh);
    container-type: inline-size;
  }

  .mcp-table {
    border-collapse: separate;
    border-spacing: 0;
  }

  .mcp-table thead {
    position: sticky;
    inset-block-start: 0;
    z-index: 1;
  }

  .mcp-dialog:modal {
    overscroll-behavior: contain;
  }

  .mcp-dialog::backdrop {
    overflow: hidden;
    overscroll-behavior: contain;
  }

  @container (width < 640px) {
    .mcp-table,
    .mcp-table thead,
    .mcp-table tbody,
    .mcp-table tr,
    .mcp-table th,
    .mcp-table td {
      display: block;
    }

    .mcp-table thead {
      display: none;
    }

    .mcp-table tbody tr {
      margin-block-end: 0.75rem;
      border: 1px solid var(--border);
      border-radius: 0.5rem;
      padding: 0.5rem;
    }

    .mcp-table td::before {
      font-weight: 600;
      color: var(--muted-foreground);
      margin-inline-end: 0.35rem;
    }

    .tokens-table td:nth-child(2)::before { content: "备注/前缀: "; }
    .tokens-table td:nth-child(3)::before { content: "角色: "; }
    .tokens-table td:nth-child(4)::before { content: "主机: "; }
    .tokens-table td:nth-child(5)::before { content: "调用: "; }
    .tokens-table td:nth-child(6)::before { content: "状态: "; }

    .audit-table td:nth-child(2)::before { content: "用户: "; }
    .audit-table td:nth-child(3)::before { content: "工具: "; }
    .audit-table td:nth-child(4)::before { content: "摘要: "; }
    .audit-table td:nth-child(5)::before { content: "结果: "; }
  }
</style>
