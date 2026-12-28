import { fileURLToPath } from "node:url";
import base from "@minibox/config/vitest";

const config = { ...base, resolve: { alias: { "@": fileURLToPath(new URL("./src", import.meta.url)) } } };

export default config;
