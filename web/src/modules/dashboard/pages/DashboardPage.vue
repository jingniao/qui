<template>
  <div class="space-y-6">
    <!-- Standard iOS Page Header -->
    <PageHeader
      title="系统总览"
    >
      <template #lead>
        <!-- Auto-refresh status indicator -->
        <div class="inline-flex items-center gap-1.5 text-sm text-ios-secondary">
          <span class="w-1.5 h-1.5 rounded-full bg-emerald-500 animate-pulse"></span>
          <span>{{ dateRefreshText }}</span>
        </div>
      </template>
      <template #actions>
        <button
          :disabled="loading"
          @click="refreshAll"
          class="ios-btn-secondary inline-flex items-center gap-1.5"
        >
          <svg :class="['w-3.5 h-3.5 text-ios-secondary', loading ? 'animate-spin' : '']" fill="none" viewBox="0 0 24 24" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 4v5h.582m15.356 2A8.001 8.001 0 004.582 9m0 0H9m11 11v-5h-.581m0 0a8.003 8.003 0 01-15.357-2m15.357 2H15" />
          </svg>
          {{ loading ? '刷新中…' : '刷新' }}
        </button>
      </template>
    </PageHeader>

    <ErrorState v-if="error" :message="error" @retry="refreshAll" />
    <p v-if="nodesError" role="alert" class="text-sm text-ios-red">{{ nodesError }}</p>
    <p v-if="usersError" role="alert" class="text-sm text-ios-red">{{ usersError }}</p>
    <p v-if="runtime.error.value" role="status" class="text-sm text-ios-orange">{{ runtime.error.value }}</p>

    <!-- The page's only skeleton: four figures, the live strip and the 480px panels. -->
    <div v-if="firstLoad" class="space-y-6">
      <LoadingSkeleton variant="cards" :rows="4" grid-class="sm:grid-cols-2 xl:grid-cols-4 !gap-4" card-class="h-[167px]" />
      <div aria-hidden="true" class="panel-card h-[46px] animate-pulse"></div>
      <LoadingSkeleton variant="cards" :rows="isOwner ? 4 : 3" grid-class="sm:grid-cols-2 xl:grid-cols-4 !gap-4" card-class="h-[480px]" />
    </div>
    <template v-else>
      <!-- ======================================================== -->
      <!-- 模式一：ADMIN (后台总览)                                   -->
      <!-- 严格对齐各模块高度、外缘边界与排版基线                         -->
      <!-- ======================================================== -->
        <div class="space-y-6">
          <!-- 1. 运行概况：4 栏核心状态指标卡片 (高度与基线统一对齐) -->
          <div class="grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-4 gap-4 items-stretch">
            <!-- 节点状态 -->
            <div v-if="!nodesReady" class="panel-card p-5 bg-white h-full">
              <div class="h-8 flex items-center text-xs font-semibold text-ios-tertiary">节点状态</div>
              <p role="status" class="mt-3 text-sm text-ios-secondary">{{ nodesError ? '暂时没有数据' : '正在加载…' }}</p>
            </div>
            <div v-else class="panel-card p-5 bg-white flex flex-col justify-between h-full">
              <div>
                <div class="flex items-center justify-between">
                  <span class="text-xs font-semibold text-ios-tertiary">节点状态</span>
                  <div class="w-8 h-8 rounded-xl bg-blue-50 text-ios-blue flex items-center justify-center shrink-0">
                    <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                      <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M5 12h14M5 12a2 2 0 01-2-2V6a2 2 0 012-2h14a2 2 0 012 2v4a2 2 0 01-2 2M5 12a2 2 0 00-2 2v4a2 2 0 002 2h14a2 2 0 002-2v-4a2 2 0 00-2-2m-2-4h.01M17 16h.01" />
                    </svg>
                  </div>
                </div>

                <div class="mt-3 flex items-baseline gap-1.5">
                  <span class="text-3xl font-bold text-ios-label tabular-nums tracking-normal">{{ adminOnlineNodesCount }}</span>
                  <span class="text-xs text-ios-tertiary font-medium">/ {{ allNodes.length }} 在线</span>
                </div>
              </div>

              <div class="mt-4 pt-3 border-t border-black/[0.04] flex items-center justify-between text-xs">
                <span
                  :class="[
                    'inline-flex items-center gap-1.5 font-medium',
                    nodeStatusTone === 'online' ? 'text-emerald-600' : nodeStatusTone === 'warning' ? 'text-amber-600' : 'text-ios-red'
                  ]"
                >
                  <span :class="['w-1.5 h-1.5 rounded-full shrink-0', nodeStatusTone === 'online' ? 'bg-emerald-500' : nodeStatusTone === 'warning' ? 'bg-amber-500' : 'bg-ios-red']"></span>
                  {{ nodeStatusSubtitle }}
                </span>
                <span class="text-ios-tertiary tabular-nums text-xs font-medium">{{ allNodes.length > 0 ? Math.round((adminOnlineNodesCount / allNodes.length) * 100) : 0 }}%</span>
              </div>
            </div>

            <!-- 服务器价值 -->
            <ServerValueCard v-if="nodesReady" :nodes="allNodes" :nodes-error="nodesError" />

            <!-- 有效用户 -->
            <div v-if="!usersReady" class="panel-card p-5 bg-white h-full">
              <div class="h-8 flex items-center text-xs font-semibold text-ios-tertiary">有效用户</div>
              <p role="status" class="mt-3 text-sm text-ios-secondary">{{ usersError ? '暂时没有数据' : '正在加载…' }}</p>
            </div>
            <div v-else class="panel-card p-5 bg-white flex flex-col justify-between h-full">
              <div>
                <div class="flex items-center justify-between">
                  <span class="text-xs font-semibold text-ios-tertiary">有效用户</span>
                  <div class="w-8 h-8 rounded-xl bg-purple-50 text-purple-600 flex items-center justify-center shrink-0">
                    <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                      <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 4.354a4 4 0 110 5.292M15 21H3v-1a6 6 0 0112 0v1zm0 0h6v-1a6 6 0 00-9-5.197M13 7a4 4 0 11-8 0 4 4 0 018 0z" />
                    </svg>
                  </div>
                </div>

                <div class="mt-3 flex items-baseline gap-1.5">
                  <span class="text-3xl font-bold text-ios-label tabular-nums tracking-normal">{{ activeUsersCount }}</span>
                  <span class="text-xs text-ios-tertiary font-medium">/ {{ allUsers.length }} 活跃</span>
                </div>
              </div>

              <div class="mt-4 pt-3 border-t border-black/[0.04] flex items-center justify-between text-xs">
                <span
                  :class="[
                    'inline-flex items-center gap-1.5 font-medium',
                    warningUsersCount > 0 ? 'text-amber-600' : 'text-emerald-600'
                  ]"
                >
                  <span :class="['w-1.5 h-1.5 rounded-full shrink-0', warningUsersCount > 0 ? 'bg-amber-500' : 'bg-emerald-500']"></span>
                  {{ warningUsersCount > 0 ? `${warningUsersCount} 位待关注` : '账号正常' }}
                </span>
                <span class="text-ios-tertiary tabular-nums text-xs font-medium">{{ allUsers.length > 0 ? Math.round((activeUsersCount / allUsers.length) * 100) : 0 }}%</span>
              </div>
            </div>

            <!-- 今日流量 -->
            <div class="panel-card p-5 bg-white flex flex-col justify-between h-full">
              <div>
                <div class="flex items-center justify-between">
                  <span class="text-xs font-semibold text-ios-tertiary">今日流量</span>
                  <div class="w-8 h-8 rounded-xl bg-orange-50 text-orange-600 flex items-center justify-center shrink-0">
                    <svg class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                      <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M13 7h8m0 0v8m0-8l-8 8-4-4-6 6" />
                    </svg>
                  </div>
                </div>

                <div class="mt-3 flex items-baseline gap-1.5">
                  <span class="text-3xl font-bold text-ios-label tabular-nums tracking-normal">
                    <TrafficValue :bytes="todayTrafficTotal" />
                  </span>
                </div>
              </div>

              <div class="mt-4 pt-3 border-t border-black/[0.04] flex items-center justify-between text-xs text-ios-secondary">
                <span>↑ <TrafficValue :bytes="todayUpload" /></span>
                <span>↓ <TrafficValue :bytes="todayDownload" /></span>
              </div>
              <p v-if="statisticsNotice" role="status" class="mt-1 text-xs text-ios-secondary">{{ statisticsNotice }}</p>
            </div>
          </div>

          <!-- 实时概况：当前连接、在线用户估计与今日阻断 -->
          <div v-if="live" class="panel-card bg-white px-5 py-3 flex flex-wrap items-center gap-x-5 gap-y-1 text-sm text-ios-secondary">
            <span>当前连接 <span class="font-semibold text-ios-label">{{ live.connections }}</span></span>
            <span>在线用户{{ live.onlineUsers === '—' ? '' : '约' }} <span class="font-semibold text-ios-label">{{ live.onlineUsers }}</span>{{ live.onlineUsers === '—' ? '' : ' 人' }}</span>
            <span>今日阻断 <span class="font-semibold text-ios-label">{{ live.blocked }}</span> 次</span>
            <span v-if="live.partial" class="text-ios-orange">部分节点未测</span>
          </div>
          <div v-else role="status" class="panel-card bg-white px-5 py-3 text-sm text-ios-secondary">
            当前连接、在线用户与今日阻断：{{ error || '正在加载…' }}
          </div>

          <!-- 2. 内容区：宽屏四列，与上方统计卡片对齐，窄屏依次换行 -->
          <div class="grid grid-cols-1 sm:grid-cols-2 xl:grid-cols-4 gap-4 items-stretch">
            <div class="min-w-0 flex flex-col">
              <!-- 待处理问题 -->
              <section v-if="dashboard && nodesReady && usersReady" class="panel-card p-4 bg-white space-y-3 h-[480px] min-h-0 overflow-hidden flex flex-col">
                <div class="flex items-center justify-between shrink-0">
                  <div>
                    <div class="flex flex-wrap items-center gap-2">
                      <h2 class="text-ios-label tracking-normal text-base font-semibold leading-normal">待处理问题</h2>
                      <span
                        v-if="pendingIssues.length > 0"
                        class="text-xs px-2 py-0.5 rounded-full font-semibold bg-rose-50 text-ios-red border border-rose-200/80"
                      >
                        {{ pendingIssues.length }} 项需关注
                      </span>
                      <span
                        v-else
                        class="text-xs text-ios-secondary"
                      >
                        系统正常
                      </span>
                    </div>
                  </div>
                </div>

                <!-- 告警列表 -->
                <div v-if="pendingIssues.length > 0" class="space-y-2 flex-1 min-h-0 overflow-y-auto overscroll-contain scrollbar-thin">
                  <router-link
                    v-for="(issue, idx) in pendingIssues"
                    :key="idx"
                    :to="issue.link"
                    class="row-link p-3 rounded-2xl border transition-all flex flex-col items-stretch gap-2"
                    :class="issue.level === 'danger' ? 'bg-rose-50/50 border-rose-200/70' : 'bg-amber-50/50 border-amber-200/70'"
                  >
                    <div class="flex items-start gap-3 min-w-0">
                      <div
                        class="w-8 h-8 rounded-xl flex items-center justify-center shrink-0 mt-0.5 text-xs font-bold"
                        :class="issue.level === 'danger' ? 'bg-rose-100 text-ios-red' : 'bg-amber-100 text-amber-700'"
                      >
                        <svg v-if="issue.level === 'danger'" class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 9v2m0 4h.01m-6.938 4h13.856c1.54 0 2.502-1.667 1.732-3L13.732 4c-.77-1.333-2.694-1.333-3.464 0L3.34 16c-.77 1.333.192 3 1.732 3z" />
                        </svg>
                        <svg v-else class="w-4 h-4" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                          <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M13 16h-1v-4h-1m1-4h.01M21 12a9 9 0 11-18 0 9 9 0 0118 0z" />
                        </svg>
                      </div>

                      <div class="min-w-0 space-y-1">
                        <div class="font-semibold text-sm text-ios-label break-words">{{ issue.title }}</div>
                        <p class="text-xs text-ios-secondary leading-relaxed">{{ issue.desc }}</p>
                        <div v-if="issue.tag" class="pt-0.5">
                          <span class="inline-block max-w-full break-all text-xs text-ios-secondary">
                            {{ issue.tag }}
                          </span>
                        </div>
                      </div>
                    </div>
                  </router-link>
                </div>

                <!-- 正常无异常状态 -->
                <div v-else class="py-3 flex-1 flex flex-col items-center justify-center text-center space-y-1.5">
                  <div class="w-8 h-8 rounded-full bg-emerald-50 text-emerald-600 flex items-center justify-center font-bold text-xs">
                    ✓
                  </div>
                  <p class="text-xs font-semibold text-ios-label">运行健康，暂无待处理告警</p>
                  <p class="text-xs text-ios-tertiary">所有节点连接活跃、代理核心运行正常。</p>
                </div>
              </section>
              <section v-else class="panel-card p-4 bg-white space-y-3 h-[480px] overflow-y-auto">
                <h2 class="text-base font-semibold text-ios-label">待处理问题</h2>
                <p role="status" class="text-sm text-ios-secondary">{{ error || nodesError || usersError || '正在加载…' }}</p>
              </section>
            </div>

            <!-- 节点流量 -->
            <div class="min-w-0 flex flex-col">
              <section v-if="statistics && nodesReady" class="panel-card p-4 bg-white h-[480px] min-h-0 overflow-hidden flex flex-col space-y-3">
                <!-- 头部：标题与时间维度切换 (本月 / 今日) -->
                <div class="flex flex-wrap items-center justify-between gap-2 shrink-0">
                  <div>
                    <h2 class="text-ios-label tracking-normal text-base font-semibold leading-normal">节点流量</h2>
                  </div>
                  <!-- 维度切换药丸按钮 -->
                  <div class="inline-flex rounded-lg bg-black/[0.05] p-0.5 text-xs font-medium select-none">
                    <button
                      type="button"
                      @click="nodeTrafficPeriod = 'month'"
                      :class="[
                        'px-2.5 py-0.5 rounded-md transition-all',
                        nodeTrafficPeriod === 'month'
                          ? 'bg-white text-ios-blue shadow-2xs font-semibold'
                          : 'text-ios-tertiary hover:text-ios-label'
                      ]"
                    >
                      本月
                    </button>
                    <button
                      type="button"
                      @click="nodeTrafficPeriod = 'today'"
                      :class="[
                        'px-2.5 py-0.5 rounded-md transition-all',
                        nodeTrafficPeriod === 'today'
                          ? 'bg-white text-ios-blue shadow-2xs font-semibold'
                          : 'text-ios-tertiary hover:text-ios-label'
                      ]"
                    >
                      今日
                    </button>
                  </div>
                </div>

                <!-- 吞吐总量与上/下行分布盒子 -->
                <div class="p-2 rounded-2xl bg-[#F8F8FA] border border-black/[0.04] space-y-1 shrink-0">
                  <div class="flex flex-wrap items-center justify-between gap-2">
                    <div class="flex flex-wrap items-baseline gap-x-2">
                      <div class="text-xs text-ios-tertiary font-medium">
                        {{ nodeTrafficPeriod === 'today' ? '今日吞吐总量' : '本月吞吐总量' }}
                      </div>
                      <div class="text-lg sm:text-xl font-bold text-ios-label tabular-nums tracking-normal">
                        <span v-if="nodeTrafficError">—</span><TrafficValue v-else :bytes="displayTotalBytes" />
                      </div>
                    </div>
                    <div class="flex items-center gap-3 text-xs">
                      <div class="text-right">
                        <span class="text-xs text-ios-tertiary block font-medium">↑ 上行</span>
                        <span class="font-semibold text-ios-label tabular-nums"><span v-if="nodeTrafficError">—</span><TrafficValue v-else :bytes="displayUploadBytes" /></span>
                      </div>
                      <div class="w-px h-6 bg-black/[0.08]"></div>
                      <div class="text-right">
                        <span class="text-xs text-ios-tertiary block font-medium">↓ 下行</span>
                        <span class="font-semibold text-ios-label tabular-nums"><span v-if="nodeTrafficError">—</span><TrafficValue v-else :bytes="displayDownloadBytes" /></span>
                      </div>
                    </div>
                  </div>

                  <p v-if="nodeTrafficError" role="status" class="text-sm text-ios-secondary">{{ nodeTrafficError }}</p>
                  <!-- 比例指示条 -->
                  <div v-else class="space-y-1">
                    <div class="w-full bg-black/[0.05] h-2 rounded-full overflow-hidden flex">
                      <template v-if="displayTotalBytes > 0">
                        <div
                          class="bg-[#0071E3] h-full transition-all duration-500"
                          :style="{ width: `${uploadRatioPercent}%` }"
                          :title="`上行: ${uploadRatioPercent}%`"
                        ></div>
                        <div
                          class="bg-[#34C759] h-full transition-all duration-500"
                          :style="{ width: `${downloadRatioPercent}%` }"
                          :title="`下行: ${downloadRatioPercent}%`"
                        ></div>
                      </template>
                      <div v-else class="w-full h-full bg-black/[0.04]"></div>
                    </div>
                    <div class="flex justify-between text-xs text-ios-tertiary">
                      <span class="flex items-center gap-1.5">
                        <span class="w-1.5 h-1.5 rounded-full" :class="displayTotalBytes > 0 ? 'bg-[#0071E3]' : 'bg-black/20'"></span>
                        上行 {{ displayTotalBytes > 0 ? `${uploadRatioPercent}%` : '0%' }}
                      </span>
                      <span class="flex items-center gap-1.5">
                        <span class="w-1.5 h-1.5 rounded-full" :class="displayTotalBytes > 0 ? 'bg-[#34C759]' : 'bg-black/20'"></span>
                        下行 {{ displayTotalBytes > 0 ? `${downloadRatioPercent}%` : '0%' }}
                      </span>
                    </div>
                  </div>
                </div>

                <!-- 节点用量排行明细 (rows stay compact at their natural height) -->
                <div class="flex-1 min-h-0 flex flex-col space-y-1.5">
                  <div class="flex items-center justify-between text-xs font-semibold text-ios-secondary px-0.5 shrink-0">
                    <span>各节点用量排行</span>
                  </div>

                  <EmptyState
                    v-if="nodeTrafficError"
                    title="本月流量无法精确计算"
                    :description="nodeTrafficError"
                  />
                  <EmptyState
                    v-else-if="allNodes.length === 0"
                    title="暂无节点"
                    description="尚未添加节点服务器，请前往节点管理配置。"
                  />

                  <div v-else class="space-y-1 flex-1 min-h-0 overflow-y-auto overscroll-contain scrollbar-thin">
                    <router-link
                      v-for="(item, index) in sortedNodeTrafficList"
                      :key="item.node.id"
                      :to="`/nodes/${item.node.id}`"
                      class="row-link px-2 py-1 rounded-xl border border-black/[0.04] bg-[#FAFAFA]/70 hover:bg-[#FAFAFA] transition-all grid grid-cols-[minmax(0,1fr)_auto] items-center gap-x-2 gap-y-0.5 text-xs"
                    >
                      <div class="flex items-center gap-1.5 min-w-0">
                        <span
                          :class="[
                            'w-4 h-4 rounded text-xs font-bold flex items-center justify-center shrink-0',
                            index === 0 ? 'bg-amber-100 text-amber-800' :
                            index === 1 ? 'bg-slate-200 text-slate-700' :
                            index === 2 ? 'bg-amber-50 text-amber-900 border border-amber-200/50' :
                            'bg-black/[0.04] text-ios-tertiary'
                          ]"
                        >
                          {{ index + 1 }}
                        </span>

                        <span
                          :class="['w-1.5 h-1.5 rounded-full shrink-0', isNodeOnline(item.node) ? 'bg-emerald-500' : serverStatus(item.node, statusNow).key === 'reconnecting' ? 'bg-amber-500' : item.node.status === 'pending' ? 'bg-neutral-400' : 'bg-ios-red']"
                          :title="nodeStatusLabel(item.node)"
                        ></span>

                        <span class="font-medium text-ios-label truncate" :title="item.node.name">{{ item.node.name }}</span>
                      </div>
                      <span class="text-ios-label text-xs font-semibold tabular-nums text-right">
                        <TrafficValue v-if="item.measured" :bytes="item.traffic" /><span v-else>—</span>
                      </span>
                      <span class="min-w-0 tabular-nums truncate" :class="connectAddress(item.node) ? 'text-ios-tertiary' : 'text-ios-orange'" :title="connectAddress(item.node) || '未设置连接地址'">
                        {{ connectAddress(item.node) || '未设置连接地址' }}
                      </span>
                      <span class="tabular-nums text-ios-tertiary text-xs text-right font-medium">
                        {{ item.share }}%
                      </span>

                      <div class="col-span-2 w-full bg-black/[0.04] h-1 rounded-full overflow-hidden">
                        <div
                          class="bg-gradient-to-r from-ios-blue to-[#5856D6] h-full rounded-full transition-all duration-500"
                          :style="{ width: `${item.traffic > 0 ? item.percent : 0}%` }"
                        ></div>
                      </div>
                    </router-link>
                  </div>

                  <!-- 底端辅助栏 -->
                  <div class="pt-2 border-t border-black/[0.04] flex justify-end text-xs text-ios-tertiary shrink-0">
                    <router-link to="/nodes" class="hover:text-ios-blue transition-colors font-medium">
                      节点管理 &rarr;
                    </router-link>
                  </div>
                </div>
              </section>
              <section v-else class="panel-card p-4 bg-white space-y-3 h-[480px] overflow-y-auto">
                <h2 class="text-base font-semibold text-ios-label">节点流量</h2>
                <p role="status" class="text-sm text-ios-secondary">{{ nodesError || statisticsNotice || '正在加载…' }}</p>
              </section>
            </div>
            <!-- 用户用量与到期 -->
            <section v-if="usersReady"
              :class="[
                'panel-card min-w-0 p-4 bg-white h-[480px] min-h-0 overflow-hidden flex flex-col space-y-3',
                isOwner ? '' : 'sm:col-span-2'
              ]"
            >
              <div class="flex flex-wrap items-center justify-between gap-2 shrink-0">
                <div>
                  <h2 class="text-ios-label tracking-normal text-base font-semibold leading-normal">用户用量与到期</h2>
                </div>
                <router-link to="/users" class="text-xs font-semibold text-ios-blue hover:underline">
                  全部用户 &rarr;
                </router-link>
              </div>

              <div v-if="allUsers.length === 0" class="text-xs text-ios-tertiary py-5 text-center flex-1 flex items-center justify-center">
                暂无用户账户
              </div>

              <div v-else class="space-y-2 flex-1 min-h-0 overflow-y-auto overscroll-contain scrollbar-thin">
                <router-link
                  v-for="u in topAttentionUsers"
                  :key="u.id"
                  :to="`/users?user=${u.id}`"
                  class="row-link block p-2.5 rounded-2xl border border-black/[0.04] bg-[#FAFAFA] space-y-1.5 text-xs"
                >
                  <div class="flex items-center justify-between gap-2">
                    <div class="flex items-center gap-2 truncate">
                      <span class="font-semibold text-ios-label truncate">
                        {{ u.displayName || u.username }}
                      </span>
                    </div>

                    <span
                      :class="[
                        'text-xs shrink-0',
                        getUserExpiryBadgeClass(u)
                      ]"
                    >
                      {{ getUserExpiryLabel(u) }}
                    </span>
                  </div>

                  <!-- Quota progress bar -->
                  <div class="space-y-1">
                    <div class="flex flex-wrap items-center justify-between gap-x-2 text-xs text-ios-tertiary">
                      <span>累计已用: <TrafficValue :bytes="u.usedTraffic" /> · {{ resetCycleLabel(u.trafficResetCycle) }}</span>
                      <span>{{ u.trafficLimit > 0 ? `配额: ${formatGiB(u.trafficLimit)}` : '不限限额' }}</span>
                    </div>
                    <div v-if="u.trafficLimit > 0" class="w-full bg-black/[0.05] h-1.5 rounded-full overflow-hidden">
                      <div
                        class="h-full rounded-full transition-all"
                        :class="userUsagePercent(u) >= 90 ? 'bg-ios-red' : 'bg-ios-blue'"
                        :style="{ width: `${userUsagePercent(u)}%` }"
                      ></div>
                    </div>
                  </div>
                </router-link>
              </div>
            </section>

            <section v-if="!usersReady" class="panel-card min-w-0 p-4 bg-white space-y-3 h-[480px] overflow-y-auto">
              <h2 class="text-base font-semibold text-ios-label">用户用量与到期</h2>
              <p role="status" class="text-sm text-ios-secondary">{{ usersError || '正在加载…' }}</p>
            </section>

            <!-- 近期阻断 (仅 Owner 可见；只列被拦截的访问) -->
            <section v-if="isOwner && dashboard" class="panel-card min-w-0 p-4 bg-white h-[480px] min-h-0 overflow-hidden flex flex-col space-y-3">
              <div class="flex flex-wrap items-center justify-between gap-2 shrink-0">
                <div>
                  <h2 class="text-ios-label tracking-normal text-base font-semibold leading-normal">近期阻断</h2>
                </div>
                <router-link to="/access?tab=blocked" class="text-xs font-semibold text-ios-blue hover:underline">
                  全部阻断 &rarr;
                </router-link>
              </div>

              <!-- 暂无日志时的优雅等高占位 -->
              <div
                v-if="!dashboard.recentBlocked?.length"
                class="flex-1 min-h-[160px] rounded-2xl border border-dashed border-black/[0.08] flex flex-col items-center justify-center text-center p-4 space-y-2"
              >
                <div class="w-10 h-10 rounded-2xl bg-black/[0.03] text-ios-tertiary flex items-center justify-center">
                  <svg class="w-5 h-5" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="1.8" d="M9 12h6m-6 4h6m2 5H7a2 2 0 01-2-2V5a2 2 0 012-2h5.586a1 1 0 01.707.293l5.414 5.414a1 1 0 01.293.707V19a2 2 0 01-2 2z" />
                  </svg>
                </div>
                <p class="text-sm font-semibold text-ios-label">暂无阻断记录</p>
                <p class="text-xs text-ios-tertiary max-w-xs leading-relaxed">
                  节点按策略拦截访问时会显示在这里。
                </p>
              </div>

              <!-- 有日志时的紧凑列表 (flex-1 纵向撑满对齐) -->
              <div v-else class="space-y-1.5 divide-y divide-black/[0.04] flex-1 min-h-0 overflow-y-auto overscroll-contain scrollbar-thin">
                <div
                  v-for="(item, idx) in dashboard.recentBlocked"
                  :key="idx"
                  class="pt-2 first:pt-0 flex items-center justify-between gap-2 text-xs"
                >
                  <div class="min-w-0">
                    <p class="tabular-nums text-ios-label truncate font-medium text-xs">
                      {{ item.domain || item.targetIp }}
                    </p>
                    <p class="text-xs text-ios-tertiary truncate mt-0.5">
                      {{ item.userName || '匿名' }} · {{ item.nodeName }}
                    </p>
                  </div>
                  <span class="text-xs tabular-nums text-ios-quaternary shrink-0">
                    {{ formatTime(item.time).slice(11, 19) }}
                  </span>
                </div>
              </div>
            </section>
            <section v-else-if="isOwner" class="panel-card min-w-0 p-4 bg-white space-y-3 h-[480px] overflow-y-auto">
              <h2 class="text-base font-semibold text-ios-label">近期阻断</h2>
              <p role="status" class="text-sm text-ios-secondary">{{ error || '正在加载…' }}</p>
            </section>
          </div>
        </div>

    </template>


  </div>
</template>

<script setup lang="ts">
import { instantLoad } from '../../../app/instantLoad';
import { formatBytes } from '../../../app/bytes';
import { ref, computed, onMounted, onUnmounted } from 'vue';
import { pageMemory } from '../../../app/pageMemory';
import { rememberNodes } from '../../nodes/nodeSnapshots';
import { onBeforeRouteLeave, useRoute } from 'vue-router';
import { dashboardAPI, type DashboardBase } from '../api';
import { liveSummary } from '../liveSummary';
import { allPages } from '../../../app/pagination';
import { useStatistics } from '../../../app/useStatistics';
import { nodeAPI, type NodeView } from '../../nodes/api';
import { useNodeRuntime } from '../../nodes/useNodeRuntime';
import { connectAddress } from '../../nodes/nodeAddress';
import { unhealthyCoreLabel } from '../../nodes/coreSummary';
import { serverStatus } from '../../nodes/components/serverListModel';
import { describeSourceIssue, sourceAddressAlert } from '../../nodes/sourceAddress';
import { userAPI, type UserSummary } from '../../users/api';
import type { Revision } from '../../system/deploymentApi';
import { isOwner, formatTime } from '../../../app/auth';
import { panelDateLabel } from '../../../app/time';
import { nodeStatusEventChangesInventory, throttleTrailing } from '../../../app/nodeStatusEvents';
import { showToast } from '../../../app/api';
import { generateQRCodeSVG } from '../../../app/qrcode';
import PageHeader from '../../../components/PageHeader.vue';
import ServerValueCard from '../components/ServerValueCard.vue';
import TrafficValue from '../../../components/TrafficValue.vue';
import EmptyState from '../../../components/EmptyState.vue';
import LoadingSkeleton from '../../../components/LoadingSkeleton.vue';
import ErrorState from '../../../components/ErrorState.vue';
import AppDialog from '../../../components/AppDialog.vue';

const dashboard = ref<DashboardBase | null>(null);
const route = useRoute();
const { data: statistics, notice: statisticsNotice, refresh: refreshStatistics } = useStatistics(() => route.name === 'Dashboard' ? '' : undefined);
const live = computed(() => dashboard.value ? liveSummary(dashboard.value.counts) : null);
const inventoryNodes = ref<NodeView[]>([]);
const runtime = useNodeRuntime({ onInventoryChanged: () => refreshDisplayNodes() });
const allNodes = computed(() => inventoryNodes.value.flatMap(node => {
  const display = runtime.project(node);
  return display ? [display] : [];
}));
const nodesError = ref('');
const nodesReady = ref(false), usersReady = ref(false), usersError = ref('');
const allUsers = ref<UserSummary[]>([]);
const allRevisions = ref<Revision[]>([]);
const loading = ref(false);
const error = ref('');
let timer: ReturnType<typeof setInterval> | null = null;
const statusNow = runtime.statusNow;

// Dynamic Date & Auto-refresh String (panel timezone, not the browser's)
const dateRefreshText = computed(() => `${panelDateLabel(new Date())} · 30s 自动刷新`);

// ==========================================
// 1. 运行概况指标计算
// ==========================================
function isNodeOnline(node: NodeView): boolean {
  if (!node.enabled || node.deletedAt || node.maintenance) return false;
  return ['online', 'degraded', 'core_error'].includes(serverStatus(node, statusNow.value).key);
}

const adminOnlineNodesCount = computed(() => allNodes.value.filter(isNodeOnline).length);
const offlineNodesCount = computed(() => allNodes.value.filter(n => serverStatus(n, statusNow.value).key === 'offline').length);
const reconnectingNodesCount = computed(() => allNodes.value.filter(n => serverStatus(n, statusNow.value).key === 'reconnecting').length);
const pendingNodesCount = computed(() => allNodes.value.filter(n => serverStatus(n, statusNow.value).key === 'pending').length);
const maintenanceNodesCount = computed(() => allNodes.value.filter(n => serverStatus(n, statusNow.value).key === 'maintenance').length);
const disabledNodesCount = computed(() => allNodes.value.filter(n => serverStatus(n, statusNow.value).key === 'disabled').length);
const abnormalNodesCount = computed(() => allNodes.value.filter(n => ['error', 'core_error', 'degraded'].includes(serverStatus(n, statusNow.value).key)).length);
const nodeStatusTone = computed(() => offlineNodesCount.value || abnormalNodesCount.value ? 'error'
  : reconnectingNodesCount.value || pendingNodesCount.value || maintenanceNodesCount.value || disabledNodesCount.value ? 'warning' : 'online');
const nodeStatusSubtitle = computed(() => [
  offlineNodesCount.value ? `${offlineNodesCount.value} 台离线` : '',
  reconnectingNodesCount.value ? `${reconnectingNodesCount.value} 台等待恢复` : '',
  pendingNodesCount.value ? `${pendingNodesCount.value} 台待登记` : '',
  maintenanceNodesCount.value ? `${maintenanceNodesCount.value} 台维护中` : '',
  disabledNodesCount.value ? `${disabledNodesCount.value} 台已禁用` : '',
  abnormalNodesCount.value ? `${abnormalNodesCount.value} 台异常` : ''
].filter(Boolean).join(' · ') || '全部就绪');

function hasPublishedConfig(node: NodeView): boolean {
  return isNodeOnline(node) && (node.heartbeat?.current_revision || 0) > 0;
}

function isNodeCoreUnhealthy(node: NodeView): boolean {
  if (!hasPublishedConfig(node)) return false;
  const cores = node.heartbeat?.cores;
  return cores?.length ? cores.some(core => !core.healthy) : node.heartbeat?.core_healthy === false || !!node.heartbeat?.core_error;
}

function nodeStatusLabel(node: NodeView): string {
  return serverStatus(node, statusNow.value).label;
}

function isUserActive(u: UserSummary): boolean {
  return u.status === 'active' && (!u.expiresAt || Date.parse(u.expiresAt) > Date.now())
    && !(u.trafficLimit > 0 && u.usedTraffic >= u.trafficLimit);
}

const activeUsersCount = computed(() => allUsers.value.filter(isUserActive).length);

const warningUsersCount = computed(() => {
  const now = Date.now();
  return allUsers.value.filter(u => {
    if (u.status !== 'active') return false;
    if (u.trafficLimit && u.usedTraffic >= u.trafficLimit) return true;
    if (u.expiresAt) {
      const exp = new Date(u.expiresAt).getTime();
      const diffDays = (exp - now) / (1000 * 3600 * 24);
      if (diffDays <= 7) return true;
    }
    return false;
  }).length;
});

const todayUpload = computed(() => statistics.value?.todayUpload);
const todayDownload = computed(() => statistics.value?.todayDownload);
const todayTrafficTotal = computed(() => statistics.value ? statistics.value.todayUpload + statistics.value.todayDownload : undefined);

const nodeTrafficPeriod = ref<'month' | 'today'>('month');
const nodeTrafficError = computed(() => nodeTrafficPeriod.value === 'month'
  ? statistics.value?.nodeTraffic.find(n => n.historyError)?.historyError || ''
  : '');

const displayUploadBytes = computed(() => {
  if (nodeTrafficPeriod.value === 'today') {
    return statistics.value?.todayUpload ?? 0;
  }
  return statistics.value?.nodeTraffic.reduce((sum, n) => sum + n.monthUpload, 0) ?? 0;
});

const displayDownloadBytes = computed(() => {
  if (nodeTrafficPeriod.value === 'today') {
    return statistics.value?.todayDownload ?? 0;
  }
  return statistics.value?.nodeTraffic.reduce((sum, n) => sum + n.monthDownload, 0) ?? 0;
});

const displayTotalBytes = computed(() => {
  return displayUploadBytes.value + displayDownloadBytes.value;
});

const uploadRatioPercent = computed(() => {
  const total = displayTotalBytes.value;
  if (total <= 0) return 0;
  return Math.round((displayUploadBytes.value / total) * 100);
});

const downloadRatioPercent = computed(() => {
  const total = displayTotalBytes.value;
  if (total <= 0) return 0;
  return 100 - uploadRatioPercent.value;
});

// 节点流量排行列表
const sortedNodeTrafficList = computed(() => {
  // A node the page has not loaded yet (the list loads separately) is skipped
  // rather than rendered without a name.
  const list = (statistics.value?.nodeTraffic || []).flatMap(sample => {
    const cachedNode = dashboard.value?.nodes.find(n => n.id === sample.nodeId);
    const node = allNodes.value.find(n => n.id === sample.nodeId) || (cachedNode ? runtime.project(cachedNode) : null);
    if (!node) return [];
    const t = nodeTrafficPeriod.value === 'today' ? sample.todayUpload + sample.todayDownload : sample.monthUpload + sample.monthDownload;
    return [{ node, traffic: t, measured: nodeTrafficPeriod.value === 'today' ? sample.todayMeasured : sample.measured, percent: 0, share: 0 }];
  });

  list.sort((a, b) => b.traffic - a.traffic);
  const max = Math.max(1, list[0]?.traffic || 1);
  // The bar is scaled to the busiest node; the printed figure is the share of the total.
  const total = list.reduce((sum, item) => sum + item.traffic, 0);
  return list.slice(0, 5).map(item => ({
    ...item,
    percent: item.traffic > 0 ? Math.min(100, Math.max(4, Math.round((item.traffic / max) * 100))) : 0,
    share: total > 0 ? Math.round((item.traffic / total) * 100) : 0
  }));
});

// ==========================================
// 2. 待处理问题
// ==========================================
interface PendingIssue {
  title: string;
  desc: string;
  tag: string;
  level: 'danger' | 'warning';
  link: string;
}

const pendingIssues = computed<PendingIssue[]>(() => {
  const issues: PendingIssue[] = [];

  // A. 节点离线
  for (const n of allNodes.value) {
    if (n.deletedAt) continue;
    if (n.enabled === false) continue;
    if (n.maintenance) continue;
    if (isNodeOnline(n)) continue;
    if (n.status === 'pending') {
      issues.push({
        title: `节点待登记: ${n.name}`,
        desc: '等待登记。',
        tag: connectAddress(n) || '未设置连接地址',
        level: 'warning',
        link: `/nodes/${n.id}`
      });
      continue;
    }
    if (n.status === 'error') {
      issues.push({
        title: `节点异常: ${n.name}`,
        desc: '节点异常。',
        tag: connectAddress(n) || '未设置连接地址',
        level: 'danger',
        link: `/nodes/${n.id}`
      });
      continue;
    }
    const display = serverStatus(n, statusNow.value);
    if (display.key === 'reconnecting') {
      issues.push({
        title: `节点等待恢复: ${n.name}`,
        desc: display.label,
        tag: connectAddress(n) || '未设置连接地址',
        level: 'warning',
        link: `/nodes/${n.id}`
      });
      continue;
    }
    if (display.key === 'offline') {
      issues.push({
        title: `节点离线: ${n.name}`,
        desc: '心跳中断。',
        tag: connectAddress(n) || '未设置连接地址',
        level: 'danger',
        link: `/nodes/${n.id}`
      });
    }
  }

  // B. 核心异常 (core_healthy === false 或 core_error)
  for (const n of allNodes.value) {
    if (n.deletedAt) continue;
    if (isNodeCoreUnhealthy(n)) {
      issues.push({
        title: `代理核心异常: ${n.name}`,
        desc: `核心状态未通过健康检查 (${n.heartbeat?.core_error || '核心未运行'})。`,
        tag: unhealthyCoreLabel(n) || n.capabilities?.core_name || '代理核心',
        level: 'danger',
        link: `/nodes/${n.id}`
      });
    }
  }

  // B2. 出口 IP 已不在服务器上（Agent 心跳报告）
  for (const n of allNodes.value) {
    if (n.deletedAt) continue;
    const alert = sourceAddressAlert(n, serverStatus(n, statusNow.value).key);
    if (alert) {
      issues.push({
        title: `${alert.failed ? '出口 IP 检查失败' : '出口 IP 缺失'}: ${n.name}`,
        desc: alert.failed ? 'Agent 无法检查出口 IP 是否仍在服务器上，请查看 Agent 日志。' : `以下地址已不在服务器上，使用它们的流量会失败：${alert.issues.map(describeSourceIssue).join('；')}。`,
        tag: connectAddress(n) || '未设置连接地址',
        level: alert.failed ? 'warning' : 'danger',
        link: `/nodes/${n.id}`
      });
    }
  }

  // C. 配置发布失败
  const failedRevs = latestFailedRevisions(allRevisions.value);
  for (const r of failedRevs.slice(0, 3)) {
    // A deleted server's cancelled deployment (node_deleted) needs nothing more.
    if (r.resultCode === 'node_deleted') continue;
    issues.push({
      title: `配置发布失败: 版本 #${r.id}`,
      desc: r.summary || '节点配置发布未成功应用。',
      tag: dashboard.value?.nodeNames?.[r.nodeId] || allNodes.value.find(n => n.id === r.nodeId)?.name || `节点 #${r.nodeId.slice(0, 8)}`,
      level: 'warning',
      link: `/nodes/${encodeURIComponent(r.nodeId)}?tab=revisions`
    });
  }

  // D. 用户流量或到期告警 (超额或 <= 7天)
  for (const u of allUsers.value) {
    if (u.trafficLimit > 0 && u.usedTraffic >= u.trafficLimit) {
      issues.push({
        title: `用户流量耗尽: ${u.displayName || u.username}`,
        desc: `已消耗超出授权配额 (${formatGiB(u.usedTraffic)} / ${formatGiB(u.trafficLimit)})。`,
        tag: `@${u.username}`,
        level: 'warning',
        link: `/users?user=${u.id}`
      });
    }
    const rank = userAttentionRank(u, Date.now());
    if (rank === 1 || rank === 2) {
      issues.push({
        title: `用户${rank === 1 ? '已过期' : '7 天内到期'}: ${u.displayName || u.username}`,
        desc: getUserExpiryLabel(u),
        tag: `@${u.username}`,
        level: 'warning',
        link: `/users?user=${u.id}`
      });
    }
  }

  return issues;
});

// ==========================================
// 3. 用户用量与到期提醒
// ==========================================
// 关注顺序：超额 → 已过期 → 7 天内到期 → 其余按用量百分比；禁用账号排最后。
function userAttentionRank(u: UserSummary, now: number): number {
  if (u.status !== 'active') return 4;
  if (u.trafficLimit > 0 && u.usedTraffic >= u.trafficLimit) return 0;
  const expiry = u.expiresAt ? Date.parse(u.expiresAt) : NaN;
  if (Number.isFinite(expiry) && expiry <= now) return 1;
  if (Number.isFinite(expiry) && expiry - now <= 7 * 86400000) return 2;
  return 3;
}

const topAttentionUsers = computed(() => {
  const now = Date.now();
  const users = [...allUsers.value];
  users.sort((a, b) => {
    const aRank = userAttentionRank(a, now), bRank = userAttentionRank(b, now);
    if (aRank !== bRank) return aRank - bRank;
    if (aRank === 1 || aRank === 2) {
      const aExpiry = a.expiresAt ? Date.parse(a.expiresAt) : Number.MAX_SAFE_INTEGER;
      const bExpiry = b.expiresAt ? Date.parse(b.expiresAt) : Number.MAX_SAFE_INTEGER;
      if (aExpiry !== bExpiry) return aExpiry - bExpiry;
    }
    const aPct = a.trafficLimit > 0 ? a.usedTraffic / a.trafficLimit : 0;
    const bPct = b.trafficLimit > 0 ? b.usedTraffic / b.trafficLimit : 0;
    return bPct - aPct;
  });
  return users.slice(0, 4);
});

// usedTraffic accumulates since account creation or the last automatic reset.
function resetCycleLabel(cycle: UserSummary['trafficResetCycle']): string {
  if (cycle === 'monthly') return '每月重置';
  if (cycle === '30days') return '每 30 天重置';
  return '不重置';
}

function userUsagePercent(u: UserSummary): number {
  if (!u.trafficLimit || u.trafficLimit <= 0) return 0;
  return Math.min(100, Math.round((u.usedTraffic / u.trafficLimit) * 100));
}

function formatGiB(bytes: number): string {
  return bytes <= 0 ? '0 GiB' : formatBytes(bytes, 1, 'GiB');
}

function latestFailedRevisions(revisions: Revision[]): Revision[] {
  const latest = new Map<string, Revision>();
  for (const revision of revisions) {
    if (!['success', 'failed'].includes(revision.status) && !['success', 'error'].includes(revision.resultCode)) continue;
    const previous = latest.get(revision.nodeId);
    if (!previous || revision.id > previous.id) latest.set(revision.nodeId, revision);
  }
  return [...latest.values()].filter(r => r.status === 'failed' || r.resultCode === 'error').sort((a, b) => b.id - a.id);
}

function getUserExpiryBadgeClass(u: UserSummary): string {
  if (u.status !== 'active') return 'text-ios-secondary';
  if (u.trafficLimit && u.usedTraffic >= u.trafficLimit) {
    return 'px-2 py-0.5 rounded-full font-medium bg-rose-50 text-ios-red border border-rose-200/80';
  }
  if (!u.expiresAt) {
    return 'text-ios-secondary';
  }
  const diffDays = (new Date(u.expiresAt).getTime() - Date.now()) / (1000 * 3600 * 24);
  if (diffDays <= 0) {
    return 'px-2 py-0.5 rounded-full font-medium bg-rose-50 text-ios-red border border-rose-200/80';
  }
  if (diffDays <= 7) {
    return 'px-2 py-0.5 rounded-full font-medium bg-amber-50 text-amber-700 border border-amber-200/80';
  }
  return 'badge-plain';
}

function getUserExpiryLabel(u: UserSummary): string {
  if (u.status !== 'active') return '已停用';
  if (u.expiresAt && Date.parse(u.expiresAt) <= Date.now()) return '已过期';
  if (u.trafficLimit && u.usedTraffic >= u.trafficLimit) {
    return '已超额';
  }
  if (!u.expiresAt) return '永久有效';
  const diffDays = Math.ceil((new Date(u.expiresAt).getTime() - Date.now()) / (1000 * 3600 * 24));
  if (diffDays <= 0) return '已过期';
  if (diffDays <= 7) return `剩 ${diffDays} 天`;
  return `有效 (余${diffDays}天)`;
}

// Data Loading
let displayRead: Promise<void> | null = null, displayReadAgain = false;
function loadDisplayNodes() {
  if (displayRead) { displayReadAgain = true; return displayRead; }
  displayRead = allPages(page => nodeAPI.choices(page, '', 100))
    .then(result => { inventoryNodes.value = result.items; nodesError.value = ''; nodesReady.value = true; })
    .catch(e => { nodesError.value = (e as Error).message; showToast(nodesError.value, 'error'); })
    .finally(() => {
      displayRead = null;
      if (displayReadAgain) { displayReadAgain = false; void loadDisplayNodes(); }
    });
  return displayRead;
}
async function loadTrafficData() {
  await Promise.all([
    loadDisplayNodes(),
    isOwner.value ? allPages(page => userAPI.summaries(page, 100)).then(result => { allUsers.value = result.items; usersError.value = ''; usersReady.value = true; }).catch(e => { usersError.value = (e as Error).message; }) : Promise.resolve().then(() => { usersReady.value = true; })
  ]);
}

async function loadDashboard() {
  try {
    dashboard.value = await dashboardAPI.base();
    allRevisions.value = dashboard.value.revisions ?? [];
    error.value = '';
  } catch (e) {
    error.value = (e as Error).message;
  }
}

const memory = pageMemory(() => 'dashboard', () => ({ dashboard: dashboard.value, nodes: allNodes.value, users: allUsers.value }), saved => {
  dashboard.value = saved.dashboard; allRevisions.value = saved.dashboard?.revisions ?? [];
  inventoryNodes.value = saved.nodes; allUsers.value = saved.users;
  nodesReady.value = true; usersReady.value = true;
});
let refreshing = false;
async function loadAll(silent = false) {
  if (refreshing) return;
  refreshing = true;
  if (!silent) loading.value = true;
  try {
    await Promise.all([loadDashboard(), loadTrafficData()]);
    if (!firstLoad.value && !error.value && !nodesError.value && !usersError.value) memory.confirm();
  } finally {
    loading.value = false;
    refreshing = false;
  }
}

function visibilityChanged() { if (!document.hidden) void loadAll(true); }
const refreshDisplayNodes = throttleTrailing(() => { if (!document.hidden) void loadDisplayNodes(); }, 1000);
function onNodeStatus(event: Event) { if (nodeStatusEventChangesInventory(event)) refreshDisplayNodes(); }
function refreshAll() {
  void loadAll();
  void refreshStatistics(true);
}
// One skeleton covers the first read; a failed read shows the page and its error.
const firstLoad = computed(() => !(dashboard.value && nodesReady.value && usersReady.value) && !error.value && !nodesError.value && !usersError.value);
onMounted(() => {
  // Heartbeats are judged by the clock of that visit until a fresh status arrives.
  if (memory.restore()) statusNow.value = memory.at;
  void instantLoad(loadAll);
  document.addEventListener('visibilitychange', visibilityChanged);
  window.addEventListener('proxy-node-status', onNodeStatus);
  timer = setInterval(() => {
    if (!document.hidden) void loadAll(true);
  }, 30000);
});

// A server opened from here shows what this page displayed until its own read.
onBeforeRouteLeave(() => { if (nodesReady.value) rememberNodes(allNodes.value, statusNow.value); });
onUnmounted(() => {
  displayReadAgain = false;
  if (timer) clearInterval(timer);
  refreshDisplayNodes.cancel();
  document.removeEventListener('visibilitychange', visibilityChanged);
  window.removeEventListener('proxy-node-status', onNodeStatus);
});
</script>
