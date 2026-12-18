@echo off
setlocal
where go >nul 2>nul
if errorlevel 1 (
  echo Install Go 1.27.3+ and add it to PATH. 1>&2
  exit /b 1
)
pushd "%~dp0" || exit /b 1
if exist .deploy\project.json (
  findstr /C:"DeploymentRegistry" deploy.json >nul
  if not errorlevel 1 (
    echo Legacy checkout. Run uv run demo/scripts/testhost_workspace.py legacy for test-* stacks or use a fresh checkout for named deployments. 1>&2
    popd
    exit /b 1
  )
)
set "GOWORK=off"
go run -modfile=demo/tools/deploy/go.mod -mod=readonly github.com/lambdawalker/go.infra.composer/deploycli/cmd/infra-deploy %*
set "result=%errorlevel%"
popd
exit /b %result%
