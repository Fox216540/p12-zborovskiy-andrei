# p12-zborovskiy-andrei

https://fox216540.github.io/p12-zborovskiy-andrei/rss.xml

Dobavit action na github

name: Build entradas index

on:
  push:
    paths:
      - "entradas/**"
      - ".github/workflows/entradas-index.yml"
  workflow_dispatch:

permissions:
  contents: write

jobs:
  build-index:
    runs-on: ubuntu-latest
    steps:
      - name: Checkout
        uses: actions/checkout@v4

      - name: Generate entradas/index.json
        run: |
          node -e '
            const fs = require("node:fs");
            const path = require("node:path");
            const dir = "entradas";
            const re = /^(\d{4}-\d{2}-\d{2})-.+\.html$/i;
            const files = fs.existsSync(dir)
              ? fs.readdirSync(dir)
                  .filter((f) => re.test(f))
                  .sort((a, b) => b.localeCompare(a))
              : [];
            fs.writeFileSync(path.join(dir, "index.json"), JSON.stringify(files, null, 2) + "\n");
          '

      - name: Commit index.json if changed
        run: |
          git config user.name "github-actions[bot]"
          git config user.email "github-actions[bot]@users.noreply.github.com"
          git add entradas/index.json
          if ! git diff --staged --quiet; then
            git commit -m "chore: update entradas/index.json [skip ci]"
            git push
          fi


y js 

const PATTERN = /^(\d{4}-\d{2}-\d{2})-.+\.html$/i;

async function getEntradas() {
  const indexUrl = new URL("./entradas/index.json", window.location.href);
  const res = await fetch(indexUrl);
  if (!res.ok) {
    throw new Error(`Ошибка загрузки индекса: ${res.status}`);
  }

  const list = await res.json();

  return list
    .map((name) => {
      const match = typeof name === "string" && name.match(PATTERN);
      if (!match) return null;
      return {
        name,
        date: match[1],
        url: new URL(encodeURIComponent(name), new URL("./entradas/", indexUrl)).href,
      };
    })
    .filter(Boolean)
    .sort((a, b) => b.date.localeCompare(a.date) || b.name.localeCompare(a.name));
}

const posts = await getEntradas();
console.log("Отфильтрованные посты:", posts);

