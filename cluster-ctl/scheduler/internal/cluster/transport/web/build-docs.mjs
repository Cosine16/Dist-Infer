import { copyFileSync, mkdirSync } from "node:fs";
import { fileURLToPath } from "node:url";

const output = "dist/assets/docs";
mkdirSync(output, { recursive: true });
for (const file of ["cluster.openapi.yaml", "manager.openapi.yaml"]) {
  copyFileSync(fileURLToPath(new URL("../../../../../../docs/api/" + file, import.meta.url)), output + "/" + file);
}
for (const file of ["swagger-ui-bundle.js", "swagger-ui.css", "swagger-ui-bundle.js.LICENSE.txt", "LICENSE", "NOTICE"]) {
  copyFileSync("node_modules/swagger-ui-dist/" + file, output + "/" + file);
}
copyFileSync("docs.html", output + "/index.html");
