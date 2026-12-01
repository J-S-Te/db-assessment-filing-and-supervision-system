import { cp, mkdir, readFile, writeFile } from 'node:fs/promises'
import { createRequire } from 'node:module'
import { dirname, join } from 'node:path'
import { gzipSync } from 'node:zlib'
import { defineConfig, type Plugin } from 'vite'
import vue from '@vitejs/plugin-vue'

/**
 * 用途 预压缩静态资源并保留原始文件供未启用 gzip 的客户端使用。
 * 参数 filepath 为实际落盘的文件路径。
 * 返回值 校验大小并按需写入 gzip 副本的任务。
 */
async function writeCompressedAsset(filepath: string) {
  const bytes = await readFile(filepath)
  if (bytes.length < 1024) return
  const compressed = gzipSync(bytes)
  if (compressed.length < bytes.length) await writeFile(filepath + '.gz', compressed)
}

/**
 * 用途 在构建阶段为静态脚本和样式预生成 gzip 文件。
 * 参数 无。
 * 返回值 仅在生产构建生效的 Vite 插件。
 */
function gzipAssets(): Plugin {
  return {
    name: 'gzip-static-assets',
    apply: 'build',
    enforce: 'post',
    /**
     * 用途 压缩实际落盘的脚本和样式，保持编码前后的文件内容一致。
     * 参数 options 为输出配置，bundle 为本次构建的资源集合。
     * 返回值 所有静态压缩文件写入后的任务。
     */
    async writeBundle(options, bundle) {
      if (!options.dir) return
      for (const filename of Object.keys(bundle)) {
        if (!/^assets\/.*\.(?:m?js|css)$/.test(filename)) continue
        await writeCompressedAsset(join(options.dir, filename))
      }
    },
  }
}

/**
 * 用途 将锁定版本的 PDF.js 与离线字体资源随应用同源提供。
 * 参数 无。
 * 返回值 同时支持 Vite 开发预览和生产构建的静态资源插件。
 */
function reviewPDFAssets(): Plugin {
  const require = createRequire(import.meta.url)
  const packagePath = require.resolve('pdfjs-dist/package.json')
  const { version } = require(packagePath) as { version: string }
  const source = dirname(packagePath)
  const assets = 'assets/review-pdf-' + version
  const files = new Map([
    ['pdf.mjs', 'build/pdf.min.mjs'], ['pdf.worker.mjs', 'build/pdf.worker.min.mjs'],
    ['LICENSE', 'LICENSE'],
  ])
  const support = new Set(['cmaps', 'standard_fonts', 'wasm', 'iccs'])
  return {
    name: 'review-pdf-assets',
    /**
     * 用途 为开发环境提供相同版本和路径的 PDF.js 资源。
     * 参数 server 为本地 Vite 开发服务器。
     * 返回值 无。
     */
    configureServer(server) {
      server.middlewares.use('/' + assets, async (request, response) => {
        const name = new URL(request.url || '/', 'http://localhost').pathname.slice(1)
        const [directory = '', file = '', extra] = name.split('/')
        const relative = files.get(name) || (support.has(directory) &&
          extra === undefined && /^[a-zA-Z0-9][a-zA-Z0-9_.-]*$/.test(file) ? name : '')
        if (!relative || !['GET', 'HEAD'].includes(request.method || '')) {
          response.writeHead(404).end()
          return
        }
        try {
          const content = await readFile(join(source, relative))
          const type = /\.m?js$/.test(name) ? 'text/javascript' : 'application/octet-stream'
          response.writeHead(200, { 'Content-Type': type, 'Content-Length': content.length })
          response.end(request.method === 'HEAD' ? undefined : content)
        } catch {
          response.writeHead(404).end()
        }
      })
    },
    /**
     * 用途 将阅读器和离线资源复制到生产镜像使用的前端目录。
     * 参数 options 为本次前端打包配置。
     * 返回值 静态资源写入任务，失败时终止构建。
     */
    async writeBundle(options) {
      if (!options.dir) return
      const target = join(options.dir, assets)
      await mkdir(target, { recursive: true })
      await Promise.all([
        ...Array.from(files, async ([name, path]) => {
          const destination = join(target, name)
          await cp(join(source, path), destination)
          if (name.endsWith('.mjs')) await writeCompressedAsset(destination)
        }),
        ...Array.from(support, directory => cp(join(source, directory), join(target, directory), { recursive: true })),
      ])
    },
  }
}

export default defineConfig({
  plugins: [vue(), gzipAssets(), reviewPDFAssets()],
  server: {
    host: '127.0.0.1',
    proxy: { '/api': 'http://127.0.0.1:18444' },
  },
})
