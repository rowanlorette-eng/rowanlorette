import esbuild from "esbuild";

await esbuild.build({
  entryPoints: ["watch.js"],
  bundle: true,
  minify: true,
  sourcemap: true,
  outfile: "bundle.js",
});
