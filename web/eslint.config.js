import js from "@eslint/js";
import reactHooks from "eslint-plugin-react-hooks";
import globals from "globals";
import tseslint from "typescript-eslint";

export default tseslint.config(
  {
    // dist is the build output, schema.d.ts is generated from api/openapi.yaml,
    // food-sw.js is a plain service worker that removes the old one (no bundler, worker globals),
    // vendor/ holds third-party scripts copied as is.
    ignores: ["dist/", "src/api/schema.d.ts", "public/food-sw.js", "public/vendor/"],
  },
  js.configs.recommended,
  ...tseslint.configs.recommended,
  {
    files: ["**/*.{ts,tsx}"],
    languageOptions: {
      ecmaVersion: 2022,
      globals: { ...globals.browser },
    },
    plugins: {
      "react-hooks": reactHooks,
    },
    rules: {
      ...reactHooks.configs.recommended.rules,
      // TypeScript already checks identifiers, no-undef only produces false
      // positives for types and JSX.
      "no-undef": "off",
      // User and agent texts render as text, never as HTML (food F8-1).
      "no-restricted-syntax": [
        "error",
        {
          selector: 'JSXAttribute[name.name="dangerouslySetInnerHTML"]',
          message: "Render texts as text, never as HTML.",
        },
      ],
      "no-restricted-properties": [
        "error",
        {
          property: "dangerouslySetInnerHTML",
          message: "Render texts as text, never as HTML.",
        },
      ],
    },
  },
  {
    files: ["vite.config.ts", "eslint.config.js", "scripts/**/*.mjs"],
    languageOptions: {
      globals: { ...globals.node },
    },
  },
);
