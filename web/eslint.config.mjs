import antfu from '@antfu/eslint-config'
import reactHooks from 'eslint-plugin-react-hooks'

// 一个文件匹配到多个配置对象时，no-restricted-imports 只有最后一个生效，所以 features 的配置要再带上 featureInternals。
const featureInternals = {
  pattern: /^(?:@\/|\.\.?\/(?:.*\/)?)features\/[^/]+\/[^/]/i,
  message: '功能之间只能通过对方的 index.ts 引用。',
}

const featureOrder = ['auth', 'mcp', 'memories', 'viewer', 'tasks', 'me', 'models', 'bot-settings', 'skills', 'usage', 'users', 'workspaces', 'overview']

const appImports = {
  pattern: /^(?:@\/|\.\.\/(?:.*\/)?)app(?:\/|$)/i,
  message: 'features、core 和 shared 不能依赖 app。',
}

// 这里会盖掉 @antfu/eslint-config 的 no-restricted-syntax，所以要带上它设置的全部选择器，也就是前两项，升级它时对照着改。
function restrictImports(...restrictions) {
  return {
    'no-restricted-imports': ['error', { patterns: restrictions.map(({ pattern, message }) => ({ regex: pattern.source, message })) }],
    'no-restricted-syntax': ['error', 'TSEnumDeclaration[const=true]', 'TSExportAssignment', ...restrictions.map(({ pattern, message }) => ({ selector: `ImportExpression[source.value=${pattern}]`, message }))],
  }
}

function restrictFeatureImports(importable) {
  return restrictImports(featureInternals, {
    pattern: /^\.\.\//,
    message: '功能内部使用相对路径，功能之外的模块用 @/ 引用。',
  }, {
    pattern: new RegExp(`^@/features/(?!(?:${importable.join('|')})(?:/|$))`, 'i'),
    message: '功能只能引用 eslint.config.mjs 的 featureOrder 里排在它前面的功能。',
  }, appImports)
}

export default antfu(
  {
    react: true,
    ignores: ['**/*.gen.ts'],
  },
  reactHooks.configs.flat.recommended,
  {
    rules: Object.fromEntries(['rules-of-hooks', 'exhaustive-deps', 'error-boundaries', 'purity', 'set-state-in-effect', 'set-state-in-render', 'static-components', 'unsupported-syntax', 'use-memo'].map(name => [`react/${name}`, 'off'])),
  },
  {
    files: ['src/**/*.{ts,tsx}'],
    rules: restrictImports(featureInternals),
  },
  {
    files: ['src/features/**/*.{ts,tsx}'],
    rules: restrictFeatureImports([]),
  },
  ...featureOrder.map((name, index) => ({
    files: [`src/features/${name}/**/*.{ts,tsx}`],
    rules: restrictFeatureImports(featureOrder.slice(0, index)),
  })),
  {
    files: ['src/core/**/*.{ts,tsx}'],
    rules: restrictImports({
      pattern: /^(?:@\/|\.\.\/(?:.*\/)?)features(?:\/|$)/i,
      message: 'core 不能依赖 features。',
    }, appImports),
  },
  {
    files: ['src/shared/**/*.{ts,tsx}'],
    rules: restrictImports({
      pattern: /^(?:@\/|\.\.\/(?:.*\/)?)(?:core|features)(?:\/|$)/i,
      message: 'shared 不能依赖 core 和 features。',
    }, appImports),
  },
  {
    files: ['**/*.d.?([cm])ts'],
    rules: { 'no-restricted-syntax': 'off' },
  },
)
