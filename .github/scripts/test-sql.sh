#!/usr/bin/env bash
# 仅连接工作流创建的数据库容器。每个用例使用自己的新库，失败时不清理或复用旧库。
set -euo pipefail
: "${DB_CONTAINER:?missing CI database service}"
driver=${1:?missing driver}
for suite in STORAGE SYSTEM HOST TABLES CODEGEN APPLY DELTA; do
  database="kit_${suite,,}"
  case "$driver" in
    mysql)
      docker exec -e MYSQL_PWD=kit-ci "$DB_CONTAINER" mysql -uroot \
        -e "CREATE DATABASE \`$database\` CHARACTER SET utf8mb4"
      dsn="root:kit-ci@tcp(127.0.0.1:13306)/$database?parseTime=true"
      ;;
    postgres)
      docker exec "$DB_CONTAINER" createdb -U postgres "$database"
      dsn="postgres://postgres:kit-ci@127.0.0.1:15432/$database?sslmode=disable"
      ;;
    *) echo "Unsupported driver: $driver" >&2; exit 2 ;;
  esac
  export "YISURKIT_${suite}_TEST_DRIVER=$driver" "YISURKIT_${suite}_TEST_DSN=$dsn"
done

go -C server test -mod=readonly -count=1 -v ./pkg/storage ./pkg/platform ./pkg/codegen \
  -run '^Test(ApplicationDatabase|SystemDatabase|HostedSystemDatabase|TablesAndBinding|DatabaseGeneration|ApplyModuleDatabase|GeneratorRevision)$'
