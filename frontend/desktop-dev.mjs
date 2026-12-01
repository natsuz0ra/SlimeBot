import { fileURLToPath } from 'node:url'
import { createServer } from 'vite'

export async function startDevServer(backendOrigin) {
  const server = await createServer({
    root: fileURLToPath(new URL('.', import.meta.url)),
    server: {
      host: '127.0.0.1',
      cors: false,
      proxy: {
        '/api/': { target: backendOrigin, changeOrigin: true },
        '/ws/': {
          target: backendOrigin,
          changeOrigin: true,
          ws: true,
          rewriteWsOrigin: true,
        },
      },
    },
  })
  try {
    await server.listen()
    return server
  } catch (error) {
    await server.close()
    throw error
  }
}
