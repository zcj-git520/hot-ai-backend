#!/usr/bin/env python3
"""比对 Go 模型与线上表结构，找出 Go 代码要用、但库里没有的列。

列名来源优先级：
  1. gorm:"column:xxx" 显式列名
  2. json:"xxx"        （多数模型用 json tag 标注了库里的列名）
  3. 字段名转 snake_case（GORM 默认列名规则）

用法：check_schema.py <go 源码根目录> [数据库名]
"""
import json
import re
import subprocess
import sys
from pathlib import Path

STRUCT_RE = re.compile(r"type\s+(\w+)\s+struct\s*\{(.*?)\n\}", re.S)
TAG_RE = re.compile(r'(gorm|json):"([^"]*)"')
TABLE_RE = re.compile(
    r"func\s+\(\s*\*?(\w+)\s*\)\s*TableName\(\)\s*string\s*\{\s*return\s+\"(\w+)\""
)
FIELD_RE = re.compile(r"^\s*([A-Z]\w*)\s+[\[\]\*\w\.]+\s+`(.*)`\s*$")


def snake(name: str) -> str:
    s = re.sub(r"([a-z0-9])([A-Z])", r"\1_\2", name)
    s = re.sub(r"([A-Z]+)([A-Z][a-z])", r"\1_\2", s)
    return s.lower()


def gorm_default_table(struct_name: str) -> str:
    s = snake(struct_name)
    if s.endswith(("s", "x", "z", "ch", "sh")):
        return s + "es"
    if s.endswith("y") and len(s) > 1 and s[-2] not in "aeiou":
        return s[:-1] + "ies"
    return s + "s"


def column_from_field(field: str, tags: dict) -> str | None:
    if "gorm" in tags:
        m = re.search(r"column:(\w+)", tags["gorm"])
        if m:
            return m.group(1)
    if "json" in tags:
        m = re.match(r"([\w]+)", tags["json"])
        if m:
            return m.group(1)
    if field in ("ID", "Id"):
        return "id"
    return snake(field)


def parse_go(root: Path, live_tables: set[str]):
    tables: dict[str, dict] = {}
    struct_to_table: dict[str, str] = {}

    files = [p for p in root.rglob("*.go") if "/.claude/" not in p.as_posix()]

    for path in files:
        text = path.read_text(encoding="utf-8", errors="replace")
        pkg = path.parent.as_posix()
        for struct_name, table in TABLE_RE.findall(text):
            # 按包作用域记录：不同包里的同名结构体是不同类型
            # （如 models.Category 与 crawler.Category 都叫 Category）
            struct_to_table[(pkg, struct_name)] = table

    for path in files:
        text = path.read_text(encoding="utf-8", errors="replace")
        pkg = path.parent.as_posix()
        for struct_name, body in STRUCT_RE.findall(text):
            table = struct_to_table.get((pkg, struct_name))
            has_pk = "primaryKey" in body
            if not table:
                # 没有显式 TableName()：按 GORM 默认命名推断。
                # 只对真正的 GORM 模型（带 primaryKey 标签）推断，
                # 否则同名 DTO（如 crawler/miniflux_client.go 里的 Category）会误报。
                if not has_pk:
                    continue
                guess = gorm_default_table(struct_name)
                table = guess if guess in live_tables else None
            if not table:
                continue
            cols = tables.setdefault(table, {})
            for line in body.split("\n"):
                fm = FIELD_RE.match(line)
                if not fm:
                    continue
                field, tag_text = fm.group(1), fm.group(2)
                tags = {k: v for k, v in TAG_RE.findall(tag_text)}
                # gorm:"-" = 非持久化字段；foreignKey = GORM 关联（非真实列）
                gtag = tags.get("gorm", "")
                if gtag.strip() == "-" or "foreignKey" in gtag or "association" in gtag:
                    continue
                if tags.get("json", "").strip() == "-":
                    continue
                col = column_from_field(field, tags)
                if not col:
                    continue
                cols.setdefault(col, {"line": line.strip()[:90]})
    return tables


def db_columns(db: str) -> dict[str, set[str]]:
    out = subprocess.run(
        ["sudo", "-n", "mysql", db, "-N", "-e",
         "SELECT TABLE_NAME, COLUMN_NAME FROM information_schema.COLUMNS "
         "WHERE TABLE_SCHEMA = DATABASE();"],
        capture_output=True, text=True, check=True,
    ).stdout
    tables: dict[str, set] = {}
    for line in out.strip().split("\n"):
        if "\t" in line:
            tbl, col = line.split("\t")
            tables.setdefault(tbl, set()).add(col)
    return tables


def main() -> int:
    root = Path(sys.argv[1] if len(sys.argv) > 1 else "/home/ubuntu/deploy/backend-src")
    db = sys.argv[2] if len(sys.argv) > 2 else "hot_ai"

    live = db_columns(db)
    go_tables = parse_go(root, set(live.keys()))

    missing_tables, missing_cols = [], []
    for table, cols in sorted(go_tables.items()):
        if table not in live:
            missing_tables.append(table)
            continue
        for col, info in sorted(cols.items()):
            if col not in live[table]:
                missing_cols.append((table, col, info))

    print(f"Go 模型涉及的表: {len(go_tables)}   库中已有表: {len(live)}")
    print()
    if missing_tables:
        print(f"!! 整表缺失 ({len(missing_tables)}):")
        for t in missing_tables:
            print(f"   - {t}")
        print()
    if missing_cols:
        print(f"!! 缺列 ({len(missing_cols)}):")
        for table, col, info in missing_cols:
            print(f"   - {table}.{col}   {info['line']}")
        print()
    if not missing_tables and not missing_cols:
        print("OK: Go 模型用到的列在库里都存在")
        return 0
    return 1


if __name__ == "__main__":
    raise SystemExit(main())
