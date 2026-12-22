const { resolveApiBase } = require('./env')

const argv = process.argv.join(' ')
const target = process.env.TARO_ENV || (argv.includes('--type tt') ? 'tt' : argv.includes('--type h5') ? 'h5' : 'weapp')

const config = {
  projectName: 'guanlan-miniprogram',
  date: '2026-12-22',
  designWidth: 750,
  deviceRatio: {
    640: 2.34 / 2,
    750: 1,
    375: 2,
    828: 1.81 / 2,
  },
  sourceRoot: 'src',
  outputRoot: `dist/${target}`,
  plugins: [],
  defineConstants: {
    API_BASE_URL: JSON.stringify(resolveApiBase()),
  },
  copy: {
    patterns: [],
    options: {},
  },
  framework: 'react',
  compiler: {
    type: 'webpack5',
    prebundle: { enable: false },
  },
  cache: { enable: false },
  mini: {
    postcss: {
      pxtransform: { enable: true, config: {} },
      cssModules: { enable: false },
    },
  },
  h5: {
    publicPath: '/',
    staticDirectory: 'static',
    postcss: {
      autoprefixer: { enable: true, config: {} },
      cssModules: { enable: false },
    },
  },
}

module.exports = function (merge) {
  if (process.env.NODE_ENV === 'development') {
    return merge({}, config, require('./dev'))
  }
  return merge({}, config, require('./prod'))
}
