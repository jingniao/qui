<template>
  <p v-if="node.deletedAt" class="panel-card p-4 text-sm text-ios-secondary">服务器已删除，设置不可修改。</p>
  <div v-else class="space-y-3.5 sm:space-y-4">
    <!-- Balanced 2-Column Responsive Settings Grid (Matching Overview Layout) -->
    <div class="grid grid-cols-1 lg:grid-cols-2 gap-3.5 sm:gap-4 items-start">
      <!-- Left Column: 基本信息, 订阅与访问控制, 程序与运维 -->
      <div class="space-y-3.5 sm:space-y-4 min-w-0">
        <!-- 1. 基本信息 Form Card -->
        <form id="server-basic" class="panel-card p-3.5 sm:p-4 bg-white space-y-3" @submit.prevent="save('basic')">
          <div class="flex items-center justify-between border-b border-black/[0.05] pb-2.5">
            <div class="flex items-center gap-2">
              <h2 class="text-ios-label text-base font-semibold leading-normal">基本信息</h2>
              <span v-if="dirty.basic" class="px-1.5 py-0.5 rounded text-xs font-medium bg-amber-50 text-amber-700 border border-amber-200/60">未保存更改</span>
              <span v-else class="px-1.5 py-0.5 rounded text-xs font-medium bg-black/[0.03] text-neutral-400">已同步</span>
            </div>
            <button
              type="submit"
              class="ios-action-btn-primary text-xs px-3 py-1 flex items-center gap-1.5"
              :disabled="!!saving"
            >
              <span v-if="saving === 'basic'" class="w-3 h-3 border-2 border-white/30 border-t-white rounded-full animate-spin"></span>
              <span>保存基本信息</span>
            </button>
          </div>

          <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5 text-xs text-ios-secondary">
            <label class="space-y-1">
              <span class="font-medium text-neutral-600 text-xs">服务器名称 <span class="text-rose-500">*</span></span>
              <input v-model.trim="form.name" required maxlength="40" class="form-input-base" />
            </label>
            <div class="sm:col-span-2 space-y-2">
              <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5">
                <div class="space-y-1.5">
                  <div class="flex items-center justify-between gap-2">
                    <span class="font-medium text-neutral-600 text-xs">公网 IP（中转 / 节点间通信）</span>
                    <span class="text-xs" :class="props.node.publicIpSource === 'selected' ? 'text-ios-blue' : 'text-ios-tertiary'">{{ publicIpSourceText }}</span>
                  </div>
                  <div class="space-y-1 rounded-xl bg-ios-bg p-2 text-xs">
                    <label class="flex items-center gap-2 cursor-pointer">
                      <input v-model="form.publicIpSelected" type="radio" value="" class="accent-ios-blue" />
                      <span>自动探测 <span class="text-ios-tertiary">(当前: {{ props.node.publicIp || '未探测到' }})</span></span>
                    </label>
                    <label v-for="cand in (props.node.publicAddresses || [])" :key="cand.address" class="flex items-center gap-2 cursor-pointer font-mono">
                      <input v-model="form.publicIpSelected" type="radio" :value="cand.address" class="accent-ios-blue" />
                      <span>{{ candidateLabel(cand) }}</span>
                    </label>
                    <label v-if="props.node.publicIpSelectionMissing && props.node.publicIpSelected" class="flex items-center gap-2 cursor-pointer font-mono text-ios-orange">
                      <input v-model="form.publicIpSelected" type="radio" :value="props.node.publicIpSelected" class="accent-ios-blue" />
                      <span>{{ props.node.publicIpSelected }} · 原手动地址</span>
                    </label>
                  </div>
                  <p v-if="props.node.publicIpSelectionMissing" role="alert" class="text-xs text-ios-orange">原手动地址不在探测结果中，请确认</p>
                </div>
                <label class="space-y-1">
                  <span class="font-medium text-neutral-600 text-xs">客户端连接地址</span>
                  <input v-model.trim="form.connectHost" class="form-input-base font-mono" placeholder="可填域名或 IP，留空使用公网 IP" />
                </label>
              </div>
              <p class="text-xs text-ios-tertiary leading-relaxed">订阅与分享链接优先使用客户端连接地址；中转、隧道与画布仍使用公网 IP。</p>
            </div>
            <label class="space-y-1">
              <span class="font-medium text-neutral-600 text-xs">地区 / 位置</span>
              <input v-model.trim="metaForm.region" class="form-input-base" placeholder="例如：🇯🇵 东京" />
            </label>
            <label class="space-y-1">
              <span class="font-medium text-neutral-600 text-xs">备注说明</span>
              <input v-model.trim="metaForm.remark" class="form-input-base" placeholder="管理员自定备注" />
            </label>
            <label class="space-y-1 sm:col-span-2">
              <span class="font-medium text-neutral-600 text-xs">线路带宽 (Mbps)</span>
              <input v-model.number="metaForm.bandwidthMbps" type="number" min="1" max="100000" class="form-input-base font-mono" placeholder="留空不限制（1 - 100000）" />
            </label>

            <!-- 默认端口分配范围 -->
            <div class="sm:col-span-2 pt-2 border-t border-black/[0.04] space-y-1.5">
              <div class="flex flex-col gap-1 xl:flex-row xl:items-center xl:justify-between xl:gap-3">
                <span class="font-medium text-neutral-700 text-xs flex items-center gap-1.5 whitespace-nowrap">
                  <svg class="w-3.5 h-3.5 text-ios-blue" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 6V4m0 2a2 2 0 100 4m0-4a2 2 0 110 4m-6 8a2 2 0 100-4m0 4a2 2 0 110-4m0 4v2m0-6V4m6 6v10m6-2a2 2 0 100-4m0 4a2 2 0 110-4m0 4v2m0-6V4" />
                  </svg>
                  <span>默认端口分配范围</span>
                </span>
                <span class="text-xs text-neutral-400 leading-relaxed">新入站随机端口使用此范围；未指定中转端口时由后端分配。留空表示未设置。</span>
              </div>
              <div class="grid grid-cols-2 gap-2.5">
                <label class="space-y-1">
                  <span class="text-neutral-500 text-xs">起始端口 (1 - 65535)</span>
                  <input
                    v-model.number="metaForm.portRangeStart"
                    type="number"
                    min="1"
                    max="65535"
                    class="form-input-base font-mono"
                    placeholder="留空不设置"
                  />
                </label>
                <label class="space-y-1">
                  <span class="text-neutral-500 text-xs">结束端口 (1 - 65535)</span>
                  <input
                    v-model.number="metaForm.portRangeEnd"
                    type="number"
                    min="1"
                    max="65535"
                    class="form-input-base font-mono"
                    placeholder="留空不设置"
                  />
                </label>
              </div>
              <p class="text-xs text-ios-tertiary">设置后，该服务器创建新节点、中转转发或加密隧道时，端口将自动从此区间内随机选取未被占用的端口。</p>
            </div>

            <!-- 整机流量 (T1)：独立保存按钮与脏标记，不作为基本信息提交的一部分 -->
            <div class="sm:col-span-2 pt-2 border-t border-black/[0.04] space-y-1.5" @keydown.enter.prevent>
              <div class="flex flex-col gap-1 xl:flex-row xl:items-center xl:justify-between xl:gap-3">
                <span class="font-medium text-neutral-700 text-xs flex items-center gap-1.5 whitespace-nowrap">
                  <svg class="w-3.5 h-3.5 text-ios-blue" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                    <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M4 7h16M4 12h16M4 17h10" />
                  </svg>
                  <span>整机流量</span>
                  <span v-if="machineDirty" class="px-1.5 py-0.5 rounded text-xs font-medium bg-amber-50 text-amber-700 border border-amber-200/60">未保存更改</span>
                  <span v-else class="px-1.5 py-0.5 rounded text-xs font-medium bg-black/[0.03] text-neutral-400">已同步</span>
                </span>
                <button
                  v-if="isOwner"
                  type="button"
                  class="ios-action-btn-primary text-xs px-3 py-1 flex items-center gap-1.5"
                  :disabled="!!saving"
                  @click="saveMachineTraffic"
                >
                  <span v-if="saving === 'machine'" class="w-3 h-3 border-2 border-white/30 border-t-white rounded-full animate-spin"></span>
                  <span>保存整机流量</span>
                </button>
              </div>
              <div class="grid grid-cols-2 gap-2.5">
                <label class="space-y-1">
                  <span class="text-neutral-500 text-xs">统计方式</span>
                  <select v-model="machineForm.method" class="form-input-base">
                    <option v-for="item in MACHINE_TRAFFIC_METHODS" :key="item.value" :value="item.value">{{ item.label }}</option>
                  </select>
                </label>
                <label class="space-y-1">
                  <span class="text-neutral-500 text-xs">流量重置日 (1 - 31)</span>
                  <input v-model.number="machineForm.resetDay" type="number" min="1" max="31" class="form-input-base font-mono" />
                </label>
                <label class="space-y-1">
                  <span class="text-neutral-500 text-xs">统计网卡</span>
                  <input
                    v-model.trim="machineForm.interfaceName"
                    list="machine-traffic-interfaces"
                    class="form-input-base font-mono"
                    :placeholder="`留空自动（${autoInterface}）`"
                  />
                  <datalist id="machine-traffic-interfaces">
                    <option v-for="name in interfaceOptions" :key="name" :value="name"></option>
                  </datalist>
                </label>
                <div class="space-y-1">
                  <span class="text-neutral-500 text-xs block">额度（留空不限）</span>
                  <div class="flex items-center gap-1.5">
                    <input v-model.trim="machineForm.allowanceValue" inputmode="decimal" class="form-input-base font-mono" placeholder="不设置" />
                    <select v-model="machineForm.allowanceUnit" class="form-input-base font-mono !w-20">
                      <option v-for="unit in MACHINE_TRAFFIC_UNITS" :key="unit" :value="unit">{{ unit }}</option>
                    </select>
                  </div>
                </div>
              </div>
              <p class="text-xs text-ios-tertiary">网卡解析：自动（{{ autoInterface }}）。切换网卡会按所选网卡重新计算本期；自动模式使用最近上报的默认路由网卡。</p>
              <p class="text-xs text-ios-tertiary">短月份按最后一天重置，使用面板时区。额度仅用于展示，不限速、不停用服务。</p>
              <p v-if="errors.machine" role="alert" class="text-xs text-ios-red font-medium">{{ errors.machine }}</p>
            </div>
          </div>

          <p v-if="errors.basic" role="alert" class="text-xs text-ios-red font-medium">{{ errors.basic }}</p>
        </form>

        <!-- 3. 订阅与访问控制 Form Card -->
        <form id="server-access" class="panel-card p-3.5 sm:p-4 bg-white space-y-3" @submit.prevent="save('access')">
          <div class="flex items-center justify-between border-b border-black/[0.05] pb-2.5">
            <div class="flex items-center gap-2">
              <h2 class="text-ios-label text-base font-semibold leading-normal">订阅与维护</h2>
              <span v-if="dirty.access" class="px-1.5 py-0.5 rounded text-xs font-medium bg-amber-50 text-amber-700 border border-amber-200/60">未保存更改</span>
              <span v-else class="px-1.5 py-0.5 rounded text-xs font-medium bg-black/[0.03] text-neutral-400">已同步</span>
            </div>
            <button
              type="submit"
              class="ios-action-btn-primary text-xs px-3 py-1 flex items-center gap-1.5"
              :disabled="!!saving"
            >
              <span v-if="saving === 'access'" class="w-3 h-3 border-2 border-white/30 border-t-white rounded-full animate-spin"></span>
              <span>保存订阅设置</span>
            </button>
          </div>

          <div class="space-y-2">
            <label class="flex items-start justify-between gap-3 p-2.5 rounded-xl bg-black/[0.02] border border-black/[0.04] cursor-pointer hover:bg-black/[0.03] transition-colors">
              <div class="space-y-0.5">
                <div class="text-xs font-semibold text-ios-label">启用服务器控制连接</div>
                <p class="text-xs text-ios-secondary">停用后将拒绝该服务器 Agent 的心跳上报与配置下发指令</p>
              </div>
              <input v-model="form.enabled" type="checkbox" class="mt-1 h-4 w-4 rounded border-gray-300 text-ios-blue focus:ring-ios-blue" />
            </label>
            <label class="flex items-start justify-between gap-3 p-2.5 rounded-xl bg-black/[0.02] border border-black/[0.04] cursor-pointer hover:bg-black/[0.03] transition-colors">
              <div class="space-y-0.5">
                <div class="text-xs font-semibold text-ios-label">允许用户订阅</div>
                <p class="text-xs text-ios-secondary">开启后该服务器绑定的节点将正常分发至前台用户订阅</p>
              </div>
              <input v-model="form.allowSubscription" type="checkbox" class="mt-1 h-4 w-4 rounded border-gray-300 text-ios-blue focus:ring-ios-blue" />
            </label>
            <label class="flex items-start justify-between gap-3 p-2.5 rounded-xl bg-black/[0.02] border border-black/[0.04] cursor-pointer hover:bg-black/[0.03] transition-colors">
              <div class="space-y-0.5">
                <div class="text-xs font-semibold text-ios-label">维护模式</div>
                <p class="text-xs text-ios-secondary">处于维护状态时将临时从用户订阅中排除，不影响节点已有配置</p>
              </div>
              <input v-model="form.maintenance" type="checkbox" class="mt-1 h-4 w-4 rounded border-gray-300 text-ios-blue focus:ring-ios-blue" />
            </label>
          </div>

          <p v-if="errors.access" role="alert" class="text-xs text-ios-red font-medium">{{ errors.access }}</p>
        </form>

        <!-- 5. 程序与运维管理 Section -->
        <section id="server-programs" class="panel-card p-3.5 sm:p-4 bg-white space-y-3">
          <div class="flex items-center justify-between border-b border-black/[0.05] pb-2.5">
            <h2 class="text-ios-label text-base font-semibold leading-normal">程序与运维</h2>
            <div class="flex items-center gap-2">
              <router-link to="/nodes/versions" class="ios-action-btn-secondary text-xs px-2.5 py-1">版本管理</router-link>
              <button v-if="isOwner && node.status === 'pending'" class="ios-action-btn-secondary text-xs px-2.5 py-1" @click="$emit('install')">安装命令</button>
            </div>
          </div>

          <!-- Status Tile -->
          <div class="bg-black/[0.02] border border-black/[0.04] rounded-xl p-2.5 text-xs text-ios-secondary flex items-center justify-between gap-2 flex-wrap">
            <div class="flex items-center gap-2">
              <span class="font-medium text-neutral-600">Agent:</span>
              <span class="font-mono font-semibold text-neutral-800">{{ node.agentVersion || '—' }}</span>
            </div>
            <div class="flex items-center gap-2">
              <span class="font-medium text-neutral-600">核心:</span>
              <span class="font-semibold text-neutral-800">{{ coreSummaryLabel(node) }}</span>
            </div>
          </div>

          <!-- 核心更新折叠面板 -->
          <details @toggle="coreUpdatesOpened ||= ($event.target as HTMLDetailsElement).open" ref="coreDetails" class="rounded-xl border border-black/[0.05] p-2.5 bg-black/[0.01]">
            <summary class="cursor-pointer text-xs font-medium text-ios-secondary hover:text-ios-blue transition-colors select-none">
              核心更新选项
            </summary>
            <div class="pt-2">
              <CoreUpdatesPanel v-if="coreUpdatesOpened" :nodes="[node]" :fixed-node-id="node.id" />
            </div>
          </details>

          <!-- 重启面板 -->
          <NodeRestartPanel :node="node" />
        </section>
      </div>

      <!-- Right Column: 续费设置, 出站网络自定义, 危险区域 -->
      <div class="space-y-3.5 sm:space-y-4 min-w-0">
        <!-- 2. 续费设置 Form Card -->
        <form id="server-renewal" class="panel-card p-3.5 sm:p-4 bg-white space-y-3" @submit.prevent="save('renewal')">
          <div class="flex items-center justify-between border-b border-black/[0.05] pb-2.5">
            <div class="flex items-center gap-2">
              <h2 class="text-ios-label text-base font-semibold leading-normal">续费</h2>
              <span v-if="dirty.renewal" class="px-1.5 py-0.5 rounded text-xs font-medium bg-amber-50 text-amber-700 border border-amber-200/60">未保存更改</span>
              <span v-else class="px-1.5 py-0.5 rounded text-xs font-medium bg-black/[0.03] text-neutral-400">已同步</span>
            </div>
            <button
              type="submit"
              class="ios-action-btn-primary text-xs px-3 py-1 flex items-center gap-1.5"
              :disabled="!!saving"
            >
              <span v-if="saving === 'renewal'" class="w-3 h-3 border-2 border-white/30 border-t-white rounded-full animate-spin"></span>
              <span>保存续费设置</span>
            </button>
          </div>

          <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5 text-xs text-ios-secondary">
            <label class="space-y-1">
              <span class="font-medium text-neutral-600 text-xs">续费日期</span>
              <input v-model="metaForm.renewDate" type="date" class="form-input-base font-mono" />
            </label>
            <label class="space-y-1">
              <span class="font-medium text-neutral-600 text-xs">提前提醒天数</span>
              <input v-model.number="metaForm.renewNoticeDays" type="number" min="0" max="60" class="form-input-base font-mono" />
            </label>
            <label class="space-y-1">
              <span class="font-medium text-neutral-600 text-xs">币种</span>
              <select v-model="metaForm.renewCurrency" class="form-input-base">
                <option v-for="c in CURRENCY_LIST" :key="c.code" :value="c.code">{{ c.label }}</option>
              </select>
            </label>
            <div class="grid grid-cols-2 gap-1.5">
              <label class="space-y-1">
                <span class="font-medium text-neutral-600 text-xs">续费价格</span>
                <input v-model="metaForm.renewPrice" type="number" min="0" step="any" class="form-input-base font-mono" placeholder="0.00" />
              </label>
              <label class="space-y-1">
                <span class="font-medium text-neutral-600 text-xs">周期</span>
                <select v-model="metaForm.renewCycle" class="form-input-base">
                  <option v-for="cycle in CYCLE_LIST" :key="cycle">{{ cycle }}</option>
                </select>
              </label>
            </div>
          </div>

          <label v-if="canAutoRenew(metaForm.renewDate, metaForm.renewCycle)" class="flex items-center gap-2 cursor-pointer text-xs font-medium text-neutral-800">
            <input v-model="metaForm.autoRenew" type="checkbox" class="rounded border-black/20 text-ios-blue" />
            <span>自动续费（过了到期日按续费周期自动顺延）</span>
          </label>

          <div v-if="metaForm.renewDate" class="bg-black/[0.02] border border-black/[0.04] rounded-lg p-2 text-xs flex items-center justify-between">
            <span class="text-neutral-500 text-xs">到期状态：</span>
            <span class="font-semibold text-neutral-800">{{ calculateRemainingDays(metaForm.renewDate).label }}</span>
          </div>

          <p v-if="errors.renewal" role="alert" class="text-xs text-ios-red font-medium">{{ errors.renewal }}</p>
        </form>

        <!-- 4. 出站网络自定义 Form Card -->
        <form id="server-network" class="panel-card p-3.5 sm:p-4 bg-white space-y-3" @submit.prevent="save('network')">
          <div class="flex items-center justify-between border-b border-black/[0.05] pb-2.5">
            <div class="flex items-center gap-2">
              <h2 class="text-ios-label text-base font-semibold leading-normal">出站网络</h2>
              <span v-if="dirty.network" class="px-1.5 py-0.5 rounded text-xs font-medium bg-amber-50 text-amber-700 border border-amber-200/60">未保存更改</span>
              <span v-else class="px-1.5 py-0.5 rounded text-xs font-medium bg-black/[0.03] text-neutral-400">已同步</span>
            </div>
            <button
              type="submit"
              class="ios-action-btn-primary text-xs px-3 py-1 flex items-center gap-1.5"
              :disabled="!!saving"
            >
              <span v-if="saving === 'network'" class="w-3 h-3 border-2 border-white/30 border-t-white rounded-full animate-spin"></span>
              <span>保存出站网络</span>
            </button>
          </div>

          <p class="text-xs text-ios-secondary leading-relaxed">
            核心源 IP / 网卡仅影响代理核心流量；服务器强制出站作用于整机新建连接。保存后需发布配置生效，选择「系统默认」清除对应设置。
          </p>

          <div class="grid grid-cols-1 sm:grid-cols-2 gap-2.5 text-xs text-ios-secondary">
            <NetworkSelect v-for="field in networkFields" :key="node.id + ':' + field.key"
              v-model="form[field.key]" :label="field.label" :options="networkOptions[field.key]" />
          </div>

          <fieldset v-if="form.outboundSourceIp" class="space-y-2 border-t border-black/[0.05] pt-2.5 text-xs text-ios-secondary">
            <legend class="font-medium text-neutral-600 text-xs">核心出站源 IP 的使用方式（代理用户的直连流量）</legend>
            <label v-for="option in EGRESS_MODE_OPTIONS" :key="'outbound-' + option.value" class="flex items-center gap-2 cursor-pointer text-neutral-800">
              <input v-model="listForm.outboundSourceMode" type="radio" name="outbound-source-mode" :value="option.value" class="text-ios-blue" />
              <span>{{ option.label }}</span>
            </label>
            <template v-if="listForm.outboundSourceMode">
              <textarea v-model="listForm.outboundListText" rows="4" class="form-input-base font-mono w-full" aria-label="核心出站名单" placeholder="每行一条：netflix.com、suffix:openai.com、keyword:google、8.8.8.8/32"></textarea>
              <div v-if="serviceSetChoices.length" class="space-y-1">
                <span class="font-medium text-neutral-600">引用规则集</span>
                <div class="flex flex-wrap gap-x-3 gap-y-1 max-h-32 overflow-y-auto">
                  <label v-for="set in serviceSetChoices" :key="set.id" class="flex items-center gap-1.5 cursor-pointer text-neutral-800">
                    <input v-model="listForm.outboundServiceIds" type="checkbox" :value="set.id" class="rounded border-black/20 text-ios-blue" />
                    <span>{{ set.name }}{{ set.enabled ? '' : '（已停用）' }}</span>
                  </label>
                </div>
              </div>
              <p v-if="serviceSetError" class="text-ios-red">{{ serviceSetError }}</p>
              <p v-if="isPublicAddress(form.outboundSourceIp)" class="text-ios-orange">这个 IP 就是服务器默认使用的地址，名单外的流量也会用它</p>
            </template>
          </fieldset>

          <fieldset v-if="form.hostSourceIpv4 || form.hostSourceIpv6" class="space-y-2 border-t border-black/[0.05] pt-2.5 text-xs text-ios-secondary">
            <legend class="font-medium text-neutral-600 text-xs">服务器强制出站 IP 的使用方式（整台服务器的流量）</legend>
            <label v-for="option in EGRESS_MODE_OPTIONS" :key="'host-' + option.value" class="flex items-center gap-2 cursor-pointer text-neutral-800">
              <input v-model="listForm.hostSourceMode" type="radio" name="host-source-mode" :value="option.value" class="text-ios-blue" />
              <span>{{ option.label }}</span>
            </label>
            <template v-if="listForm.hostSourceMode">
              <textarea v-model="listForm.hostListText" rows="4" class="form-input-base font-mono w-full" aria-label="服务器出站名单" placeholder="每行一条：example.com、1.1.1.0/24"></textarea>
              <div class="space-y-1">
                <span class="font-medium text-neutral-600">引用规则集</span>
                <div v-if="hostServiceSetChoices.length" class="flex max-h-32 flex-wrap gap-x-3 gap-y-1 overflow-y-auto">
                  <label v-for="set in hostServiceSetChoices" :key="set.id" class="flex items-center gap-1.5 text-ios-label">
                    <input v-model="listForm.hostServiceIds" type="checkbox" :value="set.id" />
                    {{ set.name }}
                  </label>
                </div>
                <p v-else-if="serviceSetsFetched">暂无可引用的规则集</p>
                <p v-for="item in hostIgnoredEntries" :key="item.id" class="text-ios-orange">「{{ item.name }}」的 {{ item.ignored }}不生效，服务器名单只用规则集里的精确域名和 IP。要按后缀或关键词选出口，请用核心出站源 IP 的名单或节点出口名单。</p>
                <p v-if="excludedHostSets.length">未列出：{{ excludedHostSets.map(set => set.name).join('、') }}（含外部来源，服务器名单不能引用）</p>
                <p v-for="set in unavailableHostSets" :key="set.id" class="flex items-center gap-2">
                  {{ set.name }}（不可用）
                  <button type="button" class="ios-action-btn-secondary" @click="listForm.hostServiceIds = listForm.hostServiceIds.filter(id => id !== set.id)">移除引用</button>
                </p>
              </div>
              <p v-if="serviceSetError" class="text-ios-red">{{ serviceSetError }}</p>
              <p>{{ HOST_LIST_HINT }}</p>
              <p v-if="isPublicAddress(form.hostSourceIpv4) || isPublicAddress(form.hostSourceIpv6)" class="text-ios-orange">这个 IP 就是服务器默认使用的地址，名单外的流量也会用它</p>
            </template>
          </fieldset>

          <p v-if="errors.network" role="alert" class="text-xs text-ios-red font-medium">{{ errors.network }}</p>
        </form>

        <!-- 6. 危险区域 Section Card -->
        <section id="server-danger" class="panel-card p-3.5 sm:p-4 bg-rose-50/20 border border-rose-200/80 space-y-3">
          <div class="flex items-center justify-between border-b border-rose-200/50 pb-2.5">
            <h2 class="text-rose-600 flex items-center gap-1.5 text-base font-semibold leading-normal">
              <svg class="w-4 h-4 text-rose-600 shrink-0" fill="none" viewBox="0 0 24 24" stroke="currentColor">
                <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 9v2m0 4h.01m-6.938 4h13.856c1.54 0 2.502-1.667 1.732-3L13.732 4c-.77-1.333-2.694-1.333-3.464 0L3.34 16c-.77 1.333.192 3 1.732 3z" />
              </svg>
              <span>危险区域</span>
            </h2>
          </div>

          <p class="text-xs text-ios-secondary leading-relaxed">
            删除前请检查配置引用与发布状态；删除后吊销节点身份，历史流量和访问记录保留。吊销证书后该服务器不能再使用当前证书建立连接。
          </p>

          <div class="flex flex-wrap gap-2.5 pt-1">
            <button type="button" class="ios-btn-danger px-3.5 py-1.5" @click="$emit('delete')">
              删除服务器
            </button>
            <button type="button" class="ios-btn-danger px-3.5 py-1.5" @click="revokeOpen = true">
              吊销证书
            </button>
          </div>

          <p v-if="errors.revoke" role="alert" class="text-xs text-ios-red font-medium">{{ errors.revoke }}</p>
        </section>
      </div>
    </div>

    <!-- Confirm Dialog for Certificate Revocation -->
    <ConfirmDialog
      v-model="revokeOpen"
      title="吊销服务器证书"
      message="吊销后此服务器不能再使用当前证书建立控制连接，已有连接也会在下一次消息校验时关闭。"
      @confirm="revoke"
    />
  </div>
</template>

<script setup lang="ts">
import { computed, reactive, ref, watch } from 'vue';
import { nodeAPI, type NodeView, type NodeSettingsInput } from '../../api';
import { type NodeMeta, loadNodeMeta, saveNodeMeta, parseRenewPrice, calculateRemainingDays, CURRENCY_LIST, CYCLE_LIST, canAutoRenew } from '../../nodeMeta';
import { isOwner } from '../../../../app/auth';
import { showToast } from '../../../../app/api';
import { invalidateStatistics } from '../../../../app/useStatistics';
import NodeRestartPanel from '../NodeRestartPanel.vue';
import CoreUpdatesPanel from '../../../system/components/CoreUpdatesPanel.vue';
import NetworkSelect from './NetworkSelect.vue';
import ConfirmDialog from '../../../../components/ConfirmDialog.vue';
import { isDirty } from './serverDetailModel';
import { coreSummaryLabel } from '../../coreSummary';
import type { HostMetrics } from '../../metrics';
import {
  MACHINE_TRAFFIC_METHODS, MACHINE_TRAFFIC_UNITS, formFromSettings, payloadFromForm, type MachineTrafficForm
} from '../../machineTrafficModel';
import { addressChanges, validConnectHost, candidateLabel, type NodeAddress } from '../../nodeAddress';
import { EGRESS_MODE_OPTIONS, HOST_LIST_HINT, emptyEgressList, formatEgressListText, hostListEligible, hostListIgnoredEntries, parseEgressListText } from '../../egressListModel';
import type { EgressMode } from '../../api';
import { policyAPI, type ServiceSet } from '../../../routing/api';
import { allPages } from '../../../../app/pagination';

const coreDetails = ref<HTMLDetailsElement>();
const coreUpdatesOpened = ref(false);

const props = defineProps<{ node: NodeView; meta: NodeMeta }>();
const emit = defineEmits<{ changed: []; install: []; delete: [] }>();

const form = reactive<NodeSettingsInput>({ ...props.node });
const metaForm = reactive({
  region: '',
  remark: '',
  renewDate: '',
  renewCurrency: 'CNY',
  renewPrice: '',
  renewCycle: '/年',
  renewNoticeDays: 7,
  autoRenew: false,
  portRangeStart: undefined as number | undefined,
  portRangeEnd: undefined as number | undefined,
  bandwidthMbps: undefined as number | undefined
});

const saving = ref('');
const revokeOpen = ref(false);
const errors = reactive<Record<string, string>>({});

// The public address is the Agent's detection unless the Owner typed one, so
// the hint names which of the two the stored value is (§11.1).
const publicIpSource = computed(() => props.node.publicIpSource);
const publicIpSourceText = computed(() => {
  if (publicIpSource.value === 'selected') return '已指定地址';
  if (publicIpSource.value === 'manual') return '手动设置';
  if (publicIpSource.value === 'auto') return '自动探测';
  return '未探测到';
});

// 整机流量 (T1): the settings are saved on their own, so they carry their own
// form copy, baseline and dirty flag instead of the basic-information snapshot.
const machineForm = reactive<MachineTrafficForm>(formFromSettings(null));
const machineBaseline = ref<MachineTrafficForm>(formFromSettings(null));
let machineGeneration = 0;
const machineSnapshot = computed<MachineTrafficForm>(() => ({
  method: machineForm.method,
  interfaceName: machineForm.interfaceName,
  allowanceValue: machineForm.allowanceValue,
  allowanceUnit: machineForm.allowanceUnit,
  allowanceBytes: machineForm.allowanceBytes,
  resetDay: machineForm.resetDay
}));
const machineDirty = computed(() => isDirty(machineSnapshot.value, machineBaseline.value));
const autoInterface = computed(() => props.node.heartbeat?.defaultRouteInterface || '—');
const interfaceOptions = computed(() => {
  const names = (props.node.heartbeat as unknown as HostMetrics)?.interfaces?.map(nic => nic.name) || [];
  return [...new Set(names)].sort();
});

// The list settings are edited as text (one entry per line) and rule set IDs;
// they are converted to the API shape only when the network group is saved.
const listForm = reactive({
  outboundSourceMode: '' as EgressMode,
  outboundListText: '',
  outboundServiceIds: [] as string[],
  hostSourceMode: '' as EgressMode,
  hostListText: '',
  hostServiceIds: [] as string[]
});

function loadListForm(node: NodeView) {
  Object.assign(listForm, {
    outboundSourceMode: node.outboundSourceMode || '',
    outboundListText: formatEgressListText(node.outboundSourceList),
    outboundServiceIds: [...(node.outboundSourceList?.serviceIds || [])],
    hostSourceMode: node.hostSourceMode || '',
    hostListText: formatEgressListText(node.hostSourceList),
    hostServiceIds: [...(node.hostSourceList?.serviceIds || [])]
  });
}

const serviceSets = ref<ServiceSet[]>([]);
const serviceSetError = ref('');
let serviceSetsLoaded = false;
// Enabled rule sets can be chosen; a disabled one stays listed only while it is
// selected, so the Owner can see and remove it.
const serviceSetChoices = computed(() => serviceSets.value.filter(set => set.enabled || listForm.outboundServiceIds.includes(set.id)));
const hostServiceSetChoices = computed(() => serviceSets.value.filter(hostListEligible));
const unavailableHostSets = computed(() => serviceSets.value.filter(set => listForm.hostServiceIds.includes(set.id) && !hostListEligible(set)));
const excludedHostSets = computed(() => serviceSets.value.filter(set => set.enabled && !hostListEligible(set) && !listForm.hostServiceIds.includes(set.id)));
const hostIgnoredEntries = computed(() => hostServiceSetChoices.value
  .filter(set => listForm.hostServiceIds.includes(set.id))
  .map(set => ({ id: set.id, name: set.name, ignored: hostListIgnoredEntries(set) }))
  .filter(item => item.ignored));
const serviceSetsFetched = ref(false);
watch(() => listForm.outboundSourceMode || listForm.hostSourceMode, async mode => {
  if (!mode || serviceSetsLoaded) return;
  serviceSetsLoaded = true;
  serviceSetError.value = '';
  try {
    serviceSets.value = (await allPages(page => policyAPI.services(page, 100, 'egress_list'))).items;
    serviceSetsFetched.value = true;
  } catch (e) {
    serviceSetsLoaded = false;
    serviceSetError.value = `读取规则集失败：${(e as Error).message}`;
  }
});

function isPublicAddress(address?: string) {
  return !!address && address === props.node.publicIp;
}

const interfacePattern = /^[A-Za-z0-9_.:-]{1,15}$/;
const networkOptions = computed(() => {
  const names = new Set(interfaceOptions.value);
  const route = props.node.heartbeat?.defaultRouteInterface;
  if (route) names.add(route);
  const addresses = (props.node.publicAddresses || []).map(({ address, source }) => {
    const nic = source.startsWith('interface:') ? source.slice('interface:'.length) : '';
    if (nic) names.add(nic);
    return { value: address, label: address + (nic ? ' · ' + nic : ' · 连接对端') };
  });
  const v4 = addresses.filter(item => ipv4(item.value));
  const v6 = addresses.filter(item => ipv6(item.value));
  return {
    outboundSourceIp: [...v4, ...v6],
    outboundInterface: [...names].filter(name => interfacePattern.test(name)).sort()
      .map(name => ({ value: name, label: name === route ? name + ' · 默认路由' : name })),
    hostSourceIpv4: v4,
    hostSourceIpv6: v6
  };
});

const networkFields = [
  { key: 'outboundSourceIp', label: '核心出站源 IP' },
  { key: 'outboundInterface', label: '核心出站网卡' },
  { key: 'hostSourceIpv4', label: '服务器强制出站 IPv4' },
  { key: 'hostSourceIpv6', label: '服务器强制出站 IPv6' }
] as const;

watch(() => props.node.id, () => {
  Object.assign(form, props.node);
  // Both addresses are strings in the form even when the API omits them, so the
  // dirty check compares what the Owner sees instead of undefined against ''.
  form.publicIpSelected = props.node.publicIpSelected || '';
  form.connectHost = props.node.connectHost || '';
  loadListForm(props.node);
  const meta = props.meta;
  const price = parseRenewPrice(meta.renewPrice, meta.renewCurrency, meta.renewCycle);
  Object.assign(metaForm, {
    region: meta.region || '',
    remark: meta.remark || '',
    renewDate: meta.renewDate || '',
    renewCurrency: price.currency,
    renewPrice: price.price,
    renewCycle: price.cycle,
    renewNoticeDays: meta.renewNoticeDays ?? 7,
    autoRenew: meta.autoRenew ?? false,
    portRangeStart: meta.portRangeStart ?? undefined,
    portRangeEnd: meta.portRangeEnd ?? undefined,
    bandwidthMbps: meta.bandwidthMbps ?? undefined
  });
  void loadMachineTraffic();
}, { immediate: true });

watch(() => props.meta, (meta) => {
  const price = parseRenewPrice(meta.renewPrice, meta.renewCurrency, meta.renewCycle);
  const incoming = {
    basic: { region: meta.region || '', remark: meta.remark || '',
      portRangeStart: meta.portRangeStart ?? undefined, portRangeEnd: meta.portRangeEnd ?? undefined,
      bandwidthMbps: meta.bandwidthMbps ?? undefined },
    renewal: { renewDate: meta.renewDate || '', renewCurrency: price.currency,
      renewPrice: price.price, renewCycle: price.cycle, renewNoticeDays: meta.renewNoticeDays ?? 7, autoRenew: meta.autoRenew ?? false }
  };
  // Merge per field: editing the name must not prevent late metadata from filling in.
  for (const group of ['basic', 'renewal'] as const) {
    const saved = baseline[group] as Record<string, unknown>;
    for (const [key, value] of Object.entries(incoming[group])) {
      if (Object.is((metaForm as Record<string, unknown>)[key], saved[key])) {
        Object.assign(metaForm, { [key]: value });
        saved[key] = value;
      }
    }
  }
});

const snapshots = computed(() => ({
  basic: {
    name: form.name,
    publicIpSelected: form.publicIpSelected ?? '',
    connectHost: form.connectHost ?? '',
    region: metaForm.region,
    remark: metaForm.remark,
    portRangeStart: metaForm.portRangeStart,
    portRangeEnd: metaForm.portRangeEnd,
    bandwidthMbps: metaForm.bandwidthMbps
  },
  renewal: {
    renewDate: metaForm.renewDate,
    renewCurrency: metaForm.renewCurrency,
    renewPrice: metaForm.renewPrice,
    renewCycle: metaForm.renewCycle,
    renewNoticeDays: metaForm.renewNoticeDays,
    autoRenew: metaForm.autoRenew
  },
  access: { enabled: form.enabled, allowSubscription: form.allowSubscription, maintenance: form.maintenance },
  network: {
    ...Object.fromEntries(networkFields.map(field => [field.key, form[field.key]])),
    outboundSourceMode: listForm.outboundSourceMode,
    outboundListText: listForm.outboundListText,
    outboundServiceIds: [...listForm.outboundServiceIds].sort(),
    hostSourceMode: listForm.hostSourceMode,
    hostListText: listForm.hostListText,
    hostServiceIds: [...listForm.hostServiceIds].sort()
  }
}));

const baseline = reactive<Record<string, unknown>>(JSON.parse(JSON.stringify(snapshots.value)));
const dirty = computed(() => Object.fromEntries(Object.entries(snapshots.value).map(([key, value]) => [key, isDirty(value, baseline[key])])));
const hasUnsaved = computed(() => machineDirty.value || Object.values(dirty.value).some(Boolean));

// The addresses the form was loaded (or last saved) with. Only a field the Owner
// moved away from these is submitted, because a non-empty public IP is stored as
// a manual value that Agent detection never replaces (§11.1).
const loadedAddresses = computed<NodeAddress>(() => {
  const basic = baseline.basic as NodeAddress;
  return { publicIpSelected: (basic as any).publicIpSelected, connectHost: basic.connectHost };
});

defineExpose({ hasUnsaved });

import { ipv4, ipv6 } from '../../networkValidation';

function validateNetwork() {
  if (form.outboundSourceIp && !ipv4(form.outboundSourceIp) && !ipv6(form.outboundSourceIp)) {
    throw new Error('核心出站源 IP 需要有效 IPv4 或 IPv6 地址');
  }
  if (form.outboundInterface && !interfacePattern.test(form.outboundInterface)) {
    throw new Error('网卡名需为 1～15 个字母、数字或 _ . : -');
  }
  if (form.hostSourceIpv4 && !ipv4(form.hostSourceIpv4)) {
    throw new Error('服务器强制出站 IPv4 格式无效');
  }
  if (form.hostSourceIpv6 && !ipv6(form.hostSourceIpv6)) {
    throw new Error('服务器强制出站 IPv6 格式无效');
  }
}

interface NetworkSnapshot {
  outboundSourceIp: string; outboundInterface: string; hostSourceIpv4: string; hostSourceIpv6: string;
  outboundSourceMode: EgressMode; outboundListText: string; outboundServiceIds: string[];
  hostSourceMode: EgressMode; hostListText: string; hostServiceIds: string[];
}

// A list mode only exists while its IP does: clearing the IP sends the
// all-traffic mode with an empty list, which the panel requires.
function networkBody(submitted: NetworkSnapshot) {
  const outboundMode = submitted.outboundSourceIp ? submitted.outboundSourceMode : '';
  const hostMode = submitted.hostSourceIpv4 || submitted.hostSourceIpv6 ? submitted.hostSourceMode : '';
  const outboundList = outboundMode ? parseEgressListText(submitted.outboundListText, false, submitted.outboundServiceIds) : emptyEgressList();
  const hostList = hostMode ? parseEgressListText(submitted.hostListText, true, submitted.hostServiceIds) : emptyEgressList();
  const outboundEntries = outboundList.domains.length + outboundList.suffixes.length + outboundList.keywords.length + outboundList.cidrs.length + outboundList.serviceIds.length;
  if (outboundMode && !outboundEntries) throw new Error('核心出站名单至少填写一条或选择一个规则集');
  if (hostMode && !hostList.domains.length && !hostList.cidrs.length && !hostList.serviceIds.length) throw new Error('服务器出站名单至少填写一条或选择一个规则集');
  return {
    outboundSourceIp: submitted.outboundSourceIp,
    outboundInterface: submitted.outboundInterface,
    hostSourceIpv4: submitted.hostSourceIpv4,
    hostSourceIpv6: submitted.hostSourceIpv6,
    outboundSourceMode: outboundMode,
    outboundSourceList: outboundList,
    hostSourceMode: hostMode,
    hostSourceList: hostList
  };
}

// Everything the update endpoint requires plus the outbound network, read from
// the server's current row so a partial save cannot reset another group. The two
// address fields stay absent unless the Owner changed them.
function settingsBody(latest: NodeView, name: string): NodeSettingsInput {
  return {
    id: latest.id,
    name,
    enabled: latest.enabled,
    allowSubscription: latest.allowSubscription,
    maintenance: latest.maintenance,
    outboundSourceIp: latest.outboundSourceIp || '',
    outboundInterface: latest.outboundInterface || '',
    hostSourceIpv4: latest.hostSourceIpv4 || '',
    hostSourceIpv6: latest.hostSourceIpv6 || ''
  };
}

// Clearing the address drops the manual mark, so the next heartbeat fills the
// detected address again (§11.1).


async function save(group: 'basic' | 'renewal' | 'access' | 'network') {
  if (saving.value || !isOwner.value) return;
  saving.value = group;
  errors[group] = '';
  try {
    if (group === 'network') validateNetwork();
    if (group === 'basic') {

      if (!validConnectHost(form.connectHost ?? '')) {
        throw new Error('客户端连接地址需为域名或 IP，不能包含协议、端口或方括号');
      }
      const hasStart = metaForm.portRangeStart !== undefined && metaForm.portRangeStart !== null && (metaForm.portRangeStart as any) !== '';
      const hasEnd = metaForm.portRangeEnd !== undefined && metaForm.portRangeEnd !== null && (metaForm.portRangeEnd as any) !== '';
      if (hasStart && hasEnd) {
        const s = Number(metaForm.portRangeStart);
        const e = Number(metaForm.portRangeEnd);
        if (!Number.isInteger(s) || !Number.isInteger(e) || s < 1 || s > 65535 || e < 1 || e > 65535) {
          throw new Error('端口范围必须在 1 到 65535 之间');
        }
        if (s > e) {
          throw new Error('起始端口不能大于结束端口');
        }
      } else if (hasStart || hasEnd) {
        throw new Error('请同时指定起始端口和结束端口，或全部留空清除范围');
      }

      if (metaForm.bandwidthMbps !== undefined && metaForm.bandwidthMbps !== null && (metaForm.bandwidthMbps as any) !== '') {
        const bw = Number(metaForm.bandwidthMbps);
        if (!Number.isInteger(bw) || bw < 1 || bw > 100000) {
          throw new Error('线路带宽需为 1 到 100000 之间的整数（Mbps），或留空');
        }
      }
    }

    const submitted = JSON.parse(JSON.stringify(snapshots.value[group]));
    const latest = await nodeAPI.get(props.node.id);
    if (group !== 'renewal') {
      await nodeAPI.save(group === 'basic'
        ? { ...settingsBody(latest, submitted.name), ...addressChanges(loadedAddresses.value, submitted) }
        : { ...settingsBody(latest, latest.name), ...(group === 'network' ? networkBody(submitted) : submitted) });
    }
    if (group === 'basic' || group === 'renewal') {
      const latestMeta = await loadNodeMeta(props.node.id);
      const metaChange = group === 'basic' ? {
        region: submitted.region,
        remark: submitted.remark,
        portRangeStart: submitted.portRangeStart ? Number(submitted.portRangeStart) : undefined,
        portRangeEnd: submitted.portRangeEnd ? Number(submitted.portRangeEnd) : undefined,
        bandwidthMbps: submitted.bandwidthMbps ? Number(submitted.bandwidthMbps) : null
      } : submitted;
      await saveNodeMeta(props.node.id, { ...latestMeta, ...metaChange });
    }
    baseline[group] = submitted;
    showToast(group === 'network' ? '出站网络已保存，发布配置后生效' : '设置已保存');
    emit('changed');
  } catch (e) {
    errors[group] = (e as Error).message;
    emit('changed');
  } finally {
    saving.value = '';
  }
}

async function saveMachineTraffic() {
  if (saving.value || !isOwner.value) return;
  const current = ++machineGeneration;
  saving.value = 'machine';
  const submitted = { ...machineSnapshot.value };
  errors.machine = '';
  try {
    const saved = await nodeAPI.saveMachineTrafficSettings(props.node.id, payloadFromForm(submitted));
    invalidateStatistics();
    if (current !== machineGeneration) return;
    mergeMachineSettings(formFromSettings(saved), submitted);
    showToast('整机流量设置已保存');
    emit('changed');
  } catch (e) {
    errors.machine = (e as Error).message;
  } finally {
    saving.value = '';
  }
}

function mergeMachineSettings(incoming: MachineTrafficForm, previous: MachineTrafficForm) {
  for (const key of Object.keys(incoming) as (keyof MachineTrafficForm)[]) {
    if (Object.is(machineForm[key], previous[key])) Object.assign(machineForm, { [key]: incoming[key] });
  }
  machineBaseline.value = { ...incoming };
}
async function loadMachineTraffic() {
  const current = ++machineGeneration;
  const id = props.node.id, previous = { ...machineBaseline.value };
  errors.machine = '';
  try {
    const settings = await nodeAPI.machineTrafficSettings(id);
    if (current !== machineGeneration || id !== props.node.id) return;
    mergeMachineSettings(formFromSettings(settings), previous);
  } catch (e) {
    errors.machine = (e as Error).message;
  }
}

async function revoke() {
  if (saving.value) return;
  saving.value = 'revoke';
  errors.revoke = '';
  try {
    await nodeAPI.revoke(props.node.id);
    showToast('服务器证书已吊销');
    emit('changed');
  } catch (e) {
    errors.revoke = (e as Error).message;
  } finally {
    saving.value = '';
  }
}
</script>

<style scoped>
#server-programs :deep(.panel-card) {
  padding: 0.875rem 1rem !important;
  border-color: rgba(0, 0, 0, 0.05);
}
</style>
