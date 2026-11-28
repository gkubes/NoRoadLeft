import { defineConfig, loadEnv } from "vite";

export default defineConfig(({ mode }) => {
  const env = loadEnv(mode, process.cwd(), "");
  return {
    server: {
      host: "localhost",
      port: 5173,
      strictPort: true,
      proxy: {
        "/api/": env.API_ORIGIN || "http://127.0.0.1:8080",
      },
    },
    plugins: [{
      name: "runtime-config",
      configureServer(server) {
        server.middlewares.use("/config.json", (_request, response) => {
          response.setHeader("Content-Type", "application/json");
          response.setHeader("Cache-Control", "no-store");
          response.end(JSON.stringify({ googleClientId: env.GOOGLE_OAUTH_CLIENT_ID || "" }));
        });
      },
    }],
  };
});
