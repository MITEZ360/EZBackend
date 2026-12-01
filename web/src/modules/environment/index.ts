import { defineWebModule } from '../types'

// 后端模块名是 environment（internal/modules/system 里的独立 Spec），
// 页面路径挂在「系统管理」下，与参数配置、字典并列。
export default defineWebModule({
  name: 'environment',
  routes: [
    {
      path: 'system/environment',
      name: 'system-environment',
      component: () => import('./pages/index.vue'),
      meta: { title: '环境设置' },
    },
  ],
  i18n: {
    '环境设置': 'Environments',
    '配置本环境名称与主题色，并维护可一键跳转的其他环境': 'Name and colour of this environment, plus the other environments you can jump to',
    '本环境由配置文件里的 app.env 决定，名称与主题色可改，标识改不了': 'This environment is identified by app.env; its name and colour are editable, the identifier is not',
    '环境标识': 'Identifier',
    '环境名称': 'Environment name',
    '访问地址': 'Address',
    '主题色': 'Theme colour',
    '协议': 'Scheme',
    '地址': 'Host',
    '端口': 'Port',
    '排序': 'Order',
    '本环境': 'This one',
    '未配置地址': 'No address',
    '未配地址': 'No address',
    '新增环境': 'New environment',
    '编辑环境': 'Edit environment',
    '删除环境': 'Delete environment',
    '确定删除环境': 'Delete this environment?',
    '删除后页头的切换列表里不再出现它，不影响已经打开的其他环境页面。': 'It disappears from the header switcher; already-open tabs are unaffected.',
    '环境已创建': 'Environment created',
    '跨环境跳转会新开标签，需要在目标环境单独登录': 'Switching opens a new tab and requires signing in there',
    '尚未配置其他环境': 'No other environments yet',
    '切换环境': 'Switch environment',
    '未知环境': 'Unknown',
    '打开该环境': 'Open',
    '搜索环境名称 / 标识 / 地址': 'Search name, identifier or address',
    '只填 IP 或域名，不要带协议与路径': 'IP or domain only, no scheme or path',
    '颜色需为 #RRGGBB': 'Colour must be #RRGGBB',
    '标识只能用小写字母开头，可含小写字母、数字、下划线、短横线': 'Lowercase letter first; lowercase letters, digits, underscore and dash allowed',
    '例如：生产环境': 'e.g. Production',
    '例如：prod': 'e.g. prod',
    '留空表示不覆盖默认品牌色': 'Leave empty to keep the default brand colour',
    '本环境不可删除': 'The current environment cannot be deleted',
    '配置文件': 'Config file',
    '该环境由配置文件声明，删不掉；去掉 app.environments 里的条目后重启即可':
      'Declared in app.environments: remove it there and restart to drop it',
    '地址由配置文件 app.environments 决定，页面不可改；要改就改配置再重启':
      'Address comes from app.environments; edit the config file and restart',
    '其他环境': 'Other environments',
    '请输入环境名称': 'Enter the environment name',
    '请输入环境标识': 'Enter the identifier',
    '与 app.env 一致才能被认作本环境；同一标识只能有一条':
      'Must match app.env to be recognised as this environment; identifiers are unique',
    '数值小的靠前，本环境始终排第一': 'Smaller sorts first; this environment always leads',
    '停用后不出现在页头切换列表里': 'Disabled environments disappear from the header switcher',
    '打开': 'Open',
    '确定删除环境「{name}」？': 'Delete environment "{name}"?',
  },
})
