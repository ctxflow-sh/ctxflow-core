// @ts-check
// The layer rules of eslint.layers.mjs with no legacy exemption: what scripts/check-layers.ts lints
// the legacy files with, to find the ones that no longer need to be on the list.
import { defineConfig } from "eslint/config";
import { layerConfigs } from "./eslint.layers.mjs";

export default defineConfig(layerConfigs([]));
