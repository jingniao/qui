import { defineConfig, type Connect } from 'vite'
import { brotliCompressSync, brotliDecompressSync, constants, gzipSync, gunzipSync } from 'node:zlib'
import compression from 'compression'
import vue from '@vitejs/plugin-vue'
import path from 'path'
import { mkdirSync, readFileSync, writeFileSync } from 'node:fs'

// https://vitejs.dev/config/
let embedOutputDirectory = path.resolve(__dirname, 'dist')
export default defineConfig({
  plugins: [vue(), {
    name: 'local-admin-login',
    configureServer(server) {
      // Compress the dev module graph and the panel's JSON, as the panel does for
      // itself. Sessions, the event stream and HMR are left alone.
      // compression supports Connect at runtime, but its declarations target Express.
      const compress = compression({
        threshold: 1024, level: 4,
        brotli: { params: { [constants.BROTLI_PARAM_QUALITY]: 4 } }
      }) as Connect.NextHandleFunction
      server.middlewares.use((req, res, next) => {
        if (req.method !== 'GET' || !/^\/(src|node_modules\/\.vite|@vite|api\/v1(?!\/(auth|events)\b))\//.test(req.url ?? '')) return next()
        compress(req, res, next)
      })
    },
    apply: 'serve',
    transformIndexHtml(_html, { originalUrl, path }) {
      const pathname = new URL(originalUrl ?? path, 'http://localhost').pathname
      if (pathname === '/login' || pathname === '/login/') {
        return [{ tag: 'meta', attrs: { name: 'qui-entry', content: 'admin' }, injectTo: 'head' }]
      }
    }
  }, {
    name: 'compressed-static-assets',
    apply: 'build',
    enforce: 'post',
    // Vite injects chunk dependency maps after user generateBundle hooks.
    // Only compress the final bytes written to disk.
    writeBundle(output, bundle) {
      for (const entry of Object.values(bundle)) {
        const name = entry.fileName
        if (!/^assets\/.+\.(js|css|svg)$/.test(name)) continue
        const file = path.resolve(output.dir ?? embedOutputDirectory, name)
        const raw = readFileSync(file)
        if (raw.length < 1024) continue
        const variants = {
          br: brotliCompressSync(raw, { params: { [constants.BROTLI_PARAM_QUALITY]: 5 } }),
          gz: gzipSync(raw, { level: 6 }),
        }
        for (const [suffix, source] of Object.entries(variants)) {
          if (source.length >= raw.length) continue
          const decoded = suffix === 'br' ? brotliDecompressSync(source) : gunzipSync(source)
          if (!decoded.equals(raw)) throw new Error('静态文件压缩校验失败 ' + name)
          writeFileSync(file + '.' + suffix, source)
        }
      }
    }
  }, {
    name: 'keep-embed-directory',
    configResolved(config) {
      embedOutputDirectory = path.resolve(config.root, config.build.outDir)
    },
    closeBundle() {
      mkdirSync(embedOutputDirectory, { recursive: true })
      writeFileSync(path.join(embedOutputDirectory, '.gitkeep'), '')
    }
  }],
  resolve: {
    alias: {
      '@': path.resolve(__dirname, 'src')
    }
  },
  build: {
    // Opening a page used to fetch about twenty files of 1 KB each. Fold small
    // shared modules together so a distant browser waits for fewer round trips.
    rollupOptions: { output: { experimentalMinChunkSize: 10000 } }
  },
  server: {
    host: '0.0.0.0',
    port: 8080,
    strictPort: true,
    open: false,
    proxy: {
      '/api': { target: 'http://127.0.0.1:8081', changeOrigin: false },
      '/healthz': { target: 'http://127.0.0.1:8081', changeOrigin: false },
      '/sub': { target: 'http://127.0.0.1:8081', changeOrigin: false }
    }
  }
})
