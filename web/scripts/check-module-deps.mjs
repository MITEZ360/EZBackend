#!/usr/bin/env node
/**
 * 前后端模块依赖校验。
 *
 * 解决的问题：前端模块能被裁掉，页面却能调用任意后端模块的接口。只要有人
 * 在页面里 import 了一个"当前发行版没装"的接口，构建照样成功，问题要等到
 * 用户点开页面看到 404 才暴露。后端有 routekit 的装配末尾审计兜底，前端
 * 一直没有对应的闸门。
 *
 * 四道检查：
 *
 *   1. 漏登记：页面实际 import 的接口对象，必须能查到归属模块；
 *      查不到就报错，逼着补 API_MODULES（新增接口不许悄悄绕过）。
 *   2. 声明不符：模块 index.ts 的 backendDeps 必须与页面实际使用的
 *      跨模块接口完全一致——少了是漏声明，多了是过期声明，两者都报错。
 *   3. 装配不符：装配清单（MODULES 环境变量）里每个模块声明的
 *      backendDeps 必须都在清单内，否则该发行版会带着"页面在、接口 404"
 *      的组合出厂。
 *   4. 幽灵模块：前端 web/src/modules/<name> 的 name 必须在后端可装配模块里
 *      （MODULE_NAMES 环境变量，由 `go run ./cmd/modlist -names` 导出）。
 *      否则这个目录会被 module-filter 永久裁掉：页面代码写了、路由永远不生效、
 *      构建也不报错——只在"为什么这个页面打不开"的时候才发现。
 *
 * 用法：
 *   make check-web-deps                                     # 四项全做
 *   MODULES="..." MODULE_NAMES="..." node scripts/check-module-deps.mjs
 *
 * MODULE_NAMES 缺失时降级为"只做 1~3"并打印警告：单独手动跑脚本调试时可以
 * 不带，但 Makefile 与 CI 一定带上，不让这条路变成绕过校验的后门。
 */

import { readdirSync, readFileSync, statSync } from 'node:fs'
import { dirname, join, relative, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const ROOT = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const SRC = join(ROOT, 'src')

/**
 * 接口对象 → 后端模块的推断规则：**约定优先，例外登记**。
 *
 *   1. 单模块文件（apikey.ts / news.ts / govconfig.ts …）：文件名即后端模块名，
 *      不用登记。新增一个 api/xxx.ts 只要后端有 xxx 模块，就自动对上。
 *   2. 聚合文件（ops.ts / system.ts）：一个文件里的对象分属七八个模块
 *      （/jobs 是 job，/logs 是 audit，/ops/cluster 是 cluster……），必须逐个登记。
 *   3. 名字对不上的文件（cn.ts 属于 cnauth）：登记这个文件的默认归属。
 *
 * 未命中上面任何一条时校验失败——漏了会立刻红灯，不会静默漂移。
 */
const API_FILE_EXCEPTIONS = {
  // 聚合文件：ops.ts 里的对象分属多个模块
  'ops.ts:jobApi': 'job',
  'ops.ts:fileApi': 'file',
  'ops.ts:logApi': 'audit',
  'ops.ts:routeApi': 'routemanage',
  'ops.ts:cacheApi': 'cacheadmin',
  'ops.ts:monitorApi': 'monitor',
  'ops.ts:configApi': 'configcenter',
  'ops.ts:clusterApi': 'cluster',

  // 聚合文件：system.ts 同理
  'system.ts:roleApi': 'role',
  'system.ts:menuApi': 'menu',
  'system.ts:deptApi': 'dept',
  'system.ts:dictApi': 'dict',
  'system.ts:configApi': 'config',
  'system.ts:noticeApi': 'notice',
  'system.ts:environmentApi': 'environment',

  // 文件名与模块名不一致
  'cn.ts:cnApi': 'cnauth',
}

/** 必须逐个登记的聚合文件：其中任何对象未登记即报错，不允许按文件名兜底 */
const AGGREGATE_FILES = new Set(['ops.ts', 'system.ts'])

/** 基础设施文件：不承载业务接口，不参与依赖推断 */
const IGNORED_API_FILES = new Set(['client.ts', 'types.ts'])

/**
 * 纯前端模块：有自己的页面与路由，但后端没有同名模块（例如只调公开接口的
 * 帮助中心）。默认为空——真要加一个，得在后端找不到同名模块的理由。
 */
const FRONT_ONLY_MODULES = new Set([])

/** 后端可装配模块名（空格/逗号分隔）。为空表示未提供，第 4 项校验跳过 */
const BACKEND_MODULES = (process.env.MODULE_NAMES ?? '')
  .split(/[\s,]+/)
  .map((s) => s.trim())
  .filter(Boolean)

/** 前端模块目录即"已知后端模块"的名单，用来校验推断出的名字是否真实存在 */
const KNOWN_MODULES = new Set(
  BACKEND_MODULES.length
    ? BACKEND_MODULES
    : readdirSync(join(SRC, 'modules')).filter((n) => statSync(join(SRC, 'modules', n)).isDirectory()),
)

/** 把一个接口对象解析成后端模块名；无法确定时记错误并返回 null */
function resolveModule(fileWithExt, name, fromFile) {
  const key = `${fileWithExt}:${name}`
  if (key in API_FILE_EXCEPTIONS) return API_FILE_EXCEPTIONS[key]

  if (AGGREGATE_FILES.has(fileWithExt)) {
    errors.push(
      `${rel(fromFile)} 用到了 ${fileWithExt} 里的 ${name}，但它是聚合文件，` +
        `必须逐个登记归属。请在 API_FILE_EXCEPTIONS 里补一行 '${key}': '<模块名>'。`,
    )
    return null
  }

  const derived = fileWithExt.replace(/\.ts$/, '')
  if (!KNOWN_MODULES.has(derived)) {
    errors.push(
      `${rel(fromFile)} 用到了 api/${fileWithExt} 的 ${name}，按约定它属于后端模块「${derived}」，` +
        `但没有这个模块。请在 API_FILE_EXCEPTIONS 里登记 '${key}' 的真实归属。`,
    )
    return null
  }
  return derived
}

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
      const mod = resolveModule(fileWithExt, name, file)
      if (!mod) continue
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

// ---------------------------------------------------------- 幽灵模块校验

if (BACKEND_MODULES.length) {
  const backend = new Set(BACKEND_MODULES)
  for (const m of mods) {
    if (backend.has(m.name) || FRONT_ONLY_MODULES.has(m.name)) continue
    errors.push(
      `前端模块「${m.name}」（src/modules/${m.name}/index.ts）在后端没有同名模块。` +
        `它会被 module-filter 永久裁掉：页面写好了、路由永远不生效、构建还不报错。` +
        `要么删掉这个目录，要么给后端加 internal/modules/${m.name}，` +
        `确实是纯前端页面的登记进 FRONT_ONLY_MODULES。`,
    )
  }
  // 反过来"后端有、前端没有"是正常的（auth 就没有前端模块，登录页属应用壳），
  // 只做提示不做拦截。
  const front = new Set(mods.map((m) => m.name))
  const noFront = BACKEND_MODULES.filter((n) => !front.has(n))
  if (noFront.length) {
    warnings.push(`后端有模块但前端没有对应页面（正常，可能由应用壳承载）：${noFront.join(' ')}`)
  }
} else {
  warnings.push(
    '未提供 MODULE_NAMES（后端模块清单），已跳过"前端模块名在后端是否存在"的校验。' +
      '请通过 make check-web-deps 运行，手动执行时补 MODULE_NAMES="$(go run ./cmd/modlist -names)"。',
  )
}

// -------------------------------------------------- 菜单路径与权限点校验

/** 前端声明的全部可访问路径：模块路由（相对 BasicLayout）与 publicRoutes（绝对） */
function frontPaths() {
  const out = new Set()
  for (const entry of readdirSync(modulesDir)) {
    const dir = join(modulesDir, entry)
    if (!statSync(dir).isDirectory()) continue
    const indexFile = join(dir, 'index.ts')
    try {
      statSync(indexFile)
    } catch {
      continue
    }
    for (const m of readFileSync(indexFile, 'utf8').matchAll(/path:\s*'([^']*)'/g)) {
      const raw = m[1].trim()
      if (!raw) continue
      out.add(raw.startsWith('/') ? raw : `/${raw}`)
    }
  }
  return out
}

let dynamicWarned = false
let checkedMenus = false
let permSummary = ''

/** 前端页面里写死的权限点（v-perm="'x:y:z'"）；动态拼接的不认，见下面的说明 */
function frontPerms() {
  const seen = new Map()
  for (const f of walk(SRC)) {
    if (!/\.(vue|ts)$/.test(f)) continue
    if (f.includes('node_modules')) continue
    const text = readFileSync(f, 'utf8')
    for (const m of text.matchAll(/v-perm="'([^']+)'"/g)) {
      if (!seen.has(m[1])) seen.set(m[1], rel(f))
    }
    // 动态拼接的权限点（v-perm="`${a}:${b}`"）无法静态判定，这里只提示一次，
    // 让人知道存在校验盲区，而不是假装校验过了。
    if (/v-perm="[^']*\$\{/.test(text) && !dynamicWarned) {
      dynamicWarned = true
      warnings.push(
        `${rel(f)} 用了动态拼接的 v-perm，脚本无法校验；` +
          `权限点建议写常量，或改用后端返回的权限集合判断。`,
      )
    }
  }
  return seen
}

const modelPath = (process.env.BACKEND_MODEL ?? '').trim()
if (modelPath) {
  let model = null
  try {
    model = JSON.parse(readFileSync(modelPath, 'utf8'))
  } catch (e) {
    errors.push(
      `读取后端模块结构失败：${modelPath}（${e.message}）。` +
        `先执行 make backend-model 生成，再重跑校验。`,
    )
  }

  if (model) {
    // 5. 菜单路径：后端每个 type=menu 的菜单都指向一个页面，页面必须在前端路由里。
    //    漏了就是点菜单空白/404，而这种错在 CI 里完全看不出来。
    const paths = frontPaths()
    const missingPages = []
    for (const mod of model.modules) {
      for (const mn of mod.menus) {
        if (mn.type !== 'menu' || !mn.path) continue
        if (paths.has(mn.path)) continue
        missingPages.push(`${mod.name} 的菜单「${mn.name}」指向 ${mn.path}`)
      }
    }
    for (const x of missingPages) {
      errors.push(
        `${x}，但前端没有任何模块声明这个路由。` +
          `点开菜单会落到空白页——请在前端模块的 routes 里补 path，或修正菜单路径。`,
      )
    }

    // 6. 权限点：前端写死的 v-perm 必须是后端声明过的。
    //    写错一个字母，按钮永远不显示，而且不会报错——只能靠人肉点页面发现。
    const declared = new Set(model.perms ?? [])
    const used = frontPerms()
    for (const [perm, file] of used) {
      if (declared.has(perm)) continue
      errors.push(
        `${file} 用了权限点「${perm}」，但后端没有任何模块声明它。` +
          `按钮会永远隐藏。改前端，或在对应模块的 Menus 里补上这个 Perm。`,
      )
    }
    checkedMenus = missingPages.length === 0
    permSummary = `${used.size} 个前端权限点在后端 ${declared.size} 个声明中`
  }
} else {
  warnings.push(
    '未提供 BACKEND_MODEL，已跳过"菜单路径有页面、权限点已声明"的校验。' +
      '请通过 make check-web-deps 运行。',
  )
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
    (modulesEnv ? `，装配清单 ${modulesEnv.split(/\s+/).length} 个模块一致` : '') +
    (BACKEND_MODULES.length ? `，全部名字在后端 ${BACKEND_MODULES.length} 个模块中` : '') +
    (checkedMenus ? '，菜单均有对应页面' : '') +
    (permSummary ? `，${permSummary}` : ''),
)
