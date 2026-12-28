import { bindings, defineConfig } from "cf/config";
import * as entrypoint from "./gateway.mjs" with { type: "cf-worker" };

// Deploy separately in the project owner's account. Supply RESULTS_SIGNING_KEY
// as an encrypted secret. Do not enable request URL logging on this origin.
export default defineConfig({
    worker: {
        name: "dayguild-project-results",
        entrypoint,
        compatibilityDate: "2025-11-01",
        env: { RESULTS: bindings.r2() },
    },
});
