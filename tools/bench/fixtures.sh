#!/usr/bin/env bash
# Builds the benchmark fixtures under $1: echo and cobra at pinned commits, and a 40-package JS workspace.
set -euo pipefail
D=$1
mkdir -p "$D"
ID=(-c user.email=bench@example.invalid -c user.name=bench)

pin() {
  local name=$1 repo=$2 sha=$3
  mkdir -p "$D/$name"
  git -C "$D/$name" init -q
  git -C "$D/$name" fetch -q --depth 1 "https://github.com/$repo.git" "$sha"
  git -C "$D/$name" checkout -q FETCH_HEAD
}

gofixture() {
  local name=$1 testflags=$2
  cat > "$D/$name/shinsoku.yml" <<YML
version: 1
gates:
  check:
    cache: {agreements: 1}
    steps:
      - id: build
        run: go build ./...
        inputs: ["**/*.go", "!**/*_test.go", "go.mod", "go.sum"]
      - id: vet
        run: go vet ./...
        inputs: ["**/*.go", "go.mod", "go.sum", "**/testdata/**"]
      - id: test
        run: go test -count=1 $testflags./...
        inputs: ["**/*.go", "go.mod", "go.sum", "**/testdata/**"]
YML
  cat > "$D/$name/turbo.json" <<'JSON'
{"$schema":"https://turborepo.com/schema.json","globalPassThroughEnv":["PATH","HOME","GOPATH","GOMODCACHE","GOROOT","GOMAXPROCS","GOCACHE","GOFLAGS","GOPROXY","GOTOOLCHAIN","TMPDIR"],
"tasks":{"build":{"inputs":["**/*.go","!**/*_test.go","go.mod","go.sum"],"outputs":[]},
"vet":{"inputs":["**/*.go","go.mod","go.sum","**/testdata/**"],"outputs":[]},
"test":{"inputs":["**/*.go","go.mod","go.sum","**/testdata/**"],"outputs":[]}}}
JSON
  printf '{"name":"bench-root","private":true,"packageManager":"npm@11.20.0","scripts":{"build":"go build ./...","vet":"go vet ./...","test":"go test -count=1 %s./..."}}\n' "$testflags" > "$D/$name/package.json"
  printf '.turbo\n.shinsoku\n' >> "$D/$name/.git/info/exclude"
}

pin echo labstack/echo 59aacddc4a13904b8a80a76f1ec838c495b5feca
gofixture echo ""
pin cobra spf13/cobra adbc8813901bba65827259daa8e22ff94ec1f30e
gofixture cobra "-skip TestBashCompletions "

J=$D/js
mkdir -p "$J"
cd "$J"
git init -q
echo '{"name":"root","private":true,"packageManager":"npm@10.9.0","workspaces":["packages/*","apps/*"]}' > package.json
echo '{"tasks":{"build":{"dependsOn":["^build"],"outputs":["dist/**"]},"lint":{},"test":{"dependsOn":["build"]}}}' > turbo.json
echo '{"cache":{"agreements":1},"tasks":{"build":{"outputs":["dist/**"]},"lint":{},"test":{"dependsOn":["build"]}}}' > shinsoku.json
echo '{"name":"root","lockfileVersion":3,"requires":true,"packages":{}}' > package-lock.json
for i in $(seq 1 36); do
  d=packages/p$i
  mkdir -p "$d/src"
  deps=""
  if [ "$i" -gt 6 ]; then deps="\"p$((i-6))\":\"*\",\"p$((i-5))\":\"*\""; fi
  echo "{\"name\":\"p$i\",\"version\":\"1.0.0\",\"scripts\":{\"build\":\"mkdir -p dist && cp src/index.js dist/\",\"lint\":\"test -f src/index.js\",\"test\":\"test -f dist/index.js\"},\"dependencies\":{$deps}}" > "$d/package.json"
  echo "export const v$i = $i;" > "$d/src/index.js"
done
for a in web docs admin api; do
  mkdir -p "apps/$a/src"
  echo "{\"name\":\"$a\",\"version\":\"1.0.0\",\"scripts\":{\"build\":\"mkdir -p dist && cp src/index.js dist/\",\"lint\":\"true\"},\"dependencies\":{\"p31\":\"*\",\"p36\":\"*\"}}" > "apps/$a/package.json"
  echo "export const app = '$a';" > "apps/$a/src/index.js"
done
printf 'node_modules\ndist\n.turbo\n.shinsoku\n' > .gitignore
git add -A
git "${ID[@]}" commit -qm fixture
