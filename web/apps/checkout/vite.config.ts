import { defineConfig } from "vite";
import react from "@vitejs/plugin-react";
import tailwindcss from "@tailwindcss/vite";
import fs from "node:fs";
import path from "node:path";

const outDir = path.resolve(import.meta.dirname, "../../../backend/internal/webui/dist/checkout");

export default defineConfig({
  plugins: [
    react(),
    tailwindcss(),
    {
      name: "preserve-gitkeep",
      closeBundle() {
        fs.writeFileSync(path.join(outDir, ".gitkeep"), "");
      },
    },
  ],
  build: {
    outDir,
    emptyOutDir: true,
  },
  server: {
    port: 5173,
    strictPort: true,
    proxy: {
      "/public": "http://127.0.0.1:8080",
      "/v1": "http://127.0.0.1:8080",
    },
  },
});
