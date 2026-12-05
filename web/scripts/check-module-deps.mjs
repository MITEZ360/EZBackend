#!/usr/bin/env node
/**
 * 前后端模块依赖校验。
 *
 * 解决的问题：前端模块能被裁掉，页面却能调用任意后端模块的接口。只要有人
 * 在页面里 import 了一个"当前发行版没装"的接口，构建照样成功，问题要等到
 * 用户点开页面看到 404 才暴露。后端有 routekit 的装配末尾审计兜底，前端
 * 一直没有对应的闸门。
 *
 * 三道检查：
 *
 *   1. 漏登记：页面实际 import 的接口对象，必须能查到归属模块；
 *      查不到就报错，逼着补 API_MODULES（新增接口不许悄悄绕过）。
 *   2. 声明不符：模块 index.ts 的 backendDeps 必须与页面实际使用的
 *      跨模块接口完全一致——少了是漏声明，多了是过期声明，两者都报错。
 *   3. 装配不符：装配清单（MODULES 环境变量）里每个模块声明的
 *      backendDeps 必须都在清单内，否则该发行版会带着"页面在、接口 404"
 *      的组合出厂。
 *
 * 用法：
 *   node scripts/check-module-deps.mjs                     # 只做 1、2
 *   MODULES="user role configcenter" node scripts/...      # 连 3 一起做
 */

import { readdirSync, readFileSync, statSync } from 'node:fs'
import { dirname, join, relative, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const SRC = join(ROOT, 'src')

/**
 * 接口对象 → 后端模块。
 *
 * 为什么不按文件名推断：ops.ts / system.ts 是聚合文件，一个文件里的对象分属
 * 七八个模块（/jobs 是 job，/logs 是 audit，/ops/cluster 是 cluster……）。
 * 按导出名登记，粒度就是真实依赖的粒度。
 *
 * 新增接口对象时必须在这里登记，否则校验失败——这是本机制唯一需要人工维护
 * 的地方，且漏了会立刻红灯，不会静默漂移。
 */
const API_MODULES = {
  // job / file / audit / routemanage / cacheadmin / monitor / configcenter / cluster
  'ops.ts:jobApi': 'job',
  'ops.ts:fileApi': 'file',
  'ops.ts:logApi': 'audit',
  'ops.ts:routeApi': 'routemanage',
  'ops.ts:cacheApi': 'cacheadmin',
  'ops.ts:monitorApi': 'monitor',
  'ops.ts:configApi': 'configcenter',
  'ops.ts:clusterApi': 'cluster',

  // role / menu / dept / dict / config / notice / environment
  'system.ts:roleApi': 'role',
  'system.ts:menuApi': 'menu',
  'system.ts:deptApi': 'dept',
  'system.ts:dictApi': 'dict',
  'system.ts:configApi': 'config',
  'system.ts:noticeApi': 'notice',
  'system.ts:environmentApi': 'environment',

  // 自包含模块：文件名即模块名
  'apikey.ts:apikeyApi': 'apikey',
  'auth.ts:authApi': 'auth',
  'auth.ts:sessionApi': 'auth',
  'auth.ts:totpApi': 'auth',
  'auth.ts:oauthApi': 'auth',
  'cn.ts:cnApi': 'cnauth',
  'dashboard.ts:dashboardApi': 'dashboard',
  'govconfig.ts:govconfigApi': 'govconfig',
  'maintenance.ts:maintenanceApi': 'maintenance',
  'maintenance.ts:downloadBackup': 'maintenance',
  'membership.ts:membershipApi': 'membership',
  'message.ts:messageApi': 'message',
  'news.ts:newsApi': 'news',
  'news.ts:newsSourceApi': 'news',
  'news.ts:newsCategoryApi': 'news',
  'registry.ts:registryApi': 'registry',
  'route.ts:govRouteApi': 'route',
  'user.ts:userApi': 'user',
}

/** 基础设施文件：不承载业务接口，不参与依赖推断 */
const IGNORED_API_FILES = new Set(['client.ts', 'types.ts'])

const errors = []
const warnings = []

function walk(dir, out = []) {
  for (const name of readdirSync(dir)) {
    const p = join(dir, name)
    if (statSync(p).isDirectory()) walk(p, out)
    else out.push(p)
  }
  return out
}

/** 解析一个文件里从 @/api/* 导入的对象名（跳过纯类型导入） */
function importsOf(file) {
  const text = readFileSync(file, 'utf8')
  const deps = []
  const re = /import\s+(type\s+)?\{([^}]*)\}\s+from\s+['"]@\/api\/([\w-]+)['"]/g
  let m
  while ((m = re.exec(text)) !== null) {
    const [, typeOnly, members, apiFile] = m
    if (typeOnly) continue // import type {...}：只借类型，不产生调用
    const fileWithExt = `${apiFile}.ts`
    if (IGNORED_API_FILES.has(fileWithExt)) continue
    for (const raw of members.split(',')) {
      const name = raw.trim().replace(/^type\s+/, '')
      if (!name || raw.trim().startsWith('type ')) continue
      const key = `${fileWithExt}:${name}`
      const mod = API_MODULES[key]
      if (!mod) {
        errors.push(
          `${rel(file)} 导入了未登记的接口对象 ${name}（来自 api/${fileWithExt}）。` +
            `请在 web/scripts/check-module-deps.mjs 的 API_MODULES 里登记它属于哪个后端模块。`,
        )
        continue
      }
      deps.push(mod)
    }
  }
  return deps
}

/** 读出模块 index.ts 的 name 与 backendDeps / optionalBackendDeps */
function moduleOf(indexFile) {
  const text = readFileSync(indexFile, 'utf8')
  const name = /name:\s*['"]([\w-]+)['"]/.exec(text)?.[1]
  const deps = arrayOf(text, 'backendDeps')
  const optional = arrayOf(text, 'optionalBackendDeps')
  return { name, deps, optional }
}

/** 从对象字面量里取字符串数组字段 */
function arrayOf(text, field) {
  const raw = new RegExp(`${field}:\\s*\\[([^\\]]*)\\]`).exec(text)?.[1] ?? ''
  return raw
    .split(',')
    .map((s) => s.trim().replace(/^['"]|['"]$/g, ''))
    .filter(Boolean)
}

function rel(p) {
  return relative(ROOT, p)
}

// ---------------------------------------------------------------- 遍历模块

const modulesDir = join(SRC, 'modules')
const mods = []

for (const entry of readdirSync(modulesDir)) {
  const dir = join(modulesDir, entry)
  if (!statSync(dir).isDirectory()) continue
  const indexFile = join(dir, 'index.ts')
  let exists = true
  try {
    statSync(indexFile)
  } catch {
    exists = false
  }
  if (!exists) continue // 只有 components/、stores/ 这类共享目录

  const { name, deps, optional } = moduleOf(indexFile)
  if (name !== entry) {
    errors.push(`${rel(indexFile)} 的 name「${name}」与目录名「${entry}」不一致，前后端清单会错位`)
  }

  // 该模块所有会发请求的文件：pages 下的页面与自身的 index.ts
  const files = [indexFile, ...walk(dir).filter((f) => /\/pages\/.*\.(vue|ts)$/.test(f))]
  const actual = new Set()
  for (const f of files) {
    for (const d of importsOf(f)) {
      if (d !== entry) actual.add(d) // 调自己的接口不算依赖
    }
  }

  const hard = new Set(deps)
  const soft = new Set(optional)
  for (const d of actual) {
    if (!hard.has(d) && !soft.has(d)) {
      errors.push(
        `模块 ${entry} 的页面调用了 ${d} 的接口，但 index.ts 没有声明。` +
          `缺了会崩就写 backendDeps，页面能降级就写 optionalBackendDeps 并在代码里用 ` +
          `hasModule('${d}') 守卫。`,
      )
    }
  }
  for (const d of [...hard, ...soft]) {
    if (!actual.has(d)) {
      errors.push(
        `模块 ${entry} 声明了依赖「${d}」，但页面并没有调用它的接口。` +
          `过期声明会让发行版被迫多装模块，请删除。`,
      )
    }
  }
  for (const d of hard) {
    if (soft.has(d)) {
      errors.push(`模块 ${entry} 同时把 ${d} 写进了 backendDeps 与 optionalBackendDeps，二选一`)
    }
  }

  mods.push({ name: entry, deps: [...hard], optional: [...soft] })
}

// ------------------------------------------------------------ 装配清单校验

const modulesEnv = (process.env.MODULES ?? '').trim()
if (modulesEnv) {
  const installed = new Set(modulesEnv.split(/[\s,]+/).filter(Boolean))
  for (const m of mods) {
    if (!installed.has(m.name)) continue
    // 只校验硬依赖；软依赖是"页面已按 hasModule 降级"的那些，允许缺席。
    for (const d of m.deps) {
      if (!installed.has(d)) {
        errors.push(
          `发行版含模块 ${m.name}，但它依赖 ${d}，清单里没有 ${d}。` +
            `装配出来的系统会在页面上留下必然 404 的入口。`,
        )
      }
    }
  }
}

// -------------------------------------------------------------------- 输出

if (warnings.length) {
  for (const w of warnings) console.warn(`警告: ${w}`)
}
if (errors.length) {
  console.error(`\n前端模块依赖校验失败（${errors.length} 项）：`)
  for (const e of errors) console.error(`  - ${e}`)
  console.error('')
  process.exit(1)
}

const total = mods.filter((m) => m.deps.length > 0).length
console.log(
  `前端模块依赖校验通过：${mods.length} 个模块，其中 ${total} 个声明了跨模块依赖` +
    (modulesEnv ? `，装配清单 ${modulesEnv.split(/\s+/).length} 个模块一致` : ''),
)
