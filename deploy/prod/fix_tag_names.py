#!/usr/bin/env python3
"""修复被逗号粘连的标签。

AI 关键词解析修复前，模型返回的 "A, B, C" 会被当成一个标签名入库。
这里把这类标签拆成独立标签，并把 article_tag_relation 指向新标签。
"""
import re
import subprocess
import sys

DB = "hot_ai"
SPLIT = re.compile(r"[、,，;；]")


def sql(query: str) -> str:
    res = subprocess.run(
        ["sudo", "-n", "mysql", DB, "-N", "-B", "-e", query],
        capture_output=True, text=True,
    )
    if res.returncode != 0:
        raise SystemExit(f"SQL 失败: {res.stderr.strip()}")
    return res.stdout.strip()


def main() -> int:
    rows = sql("SELECT id, name FROM tags WHERE name REGEXP '[,，、;；]';")
    if not rows:
        print("没有需要修复的粘连标签")
        return 0

    for line in rows.split("\n"):
        if not line.strip():
            continue
        tag_id, name = line.split("\t", 1)
        parts = [p.strip() for p in SPLIT.split(name) if p.strip()]
        if len(parts) < 2:
            continue
        print(f"  拆分标签 [{tag_id}] {name}")
        print(f"      -> {parts}")

        new_ids = []
        for part in parts:
            existing = sql(f"SELECT id FROM tags WHERE name = '{part.replace(chr(39), chr(39)*2)}' LIMIT 1;")
            if existing:
                new_ids.append(existing.strip())
                continue
            sql(
                "INSERT INTO tags (name, type, status) "
                f"VALUES ('{part.replace(chr(39), chr(39)*2)}', 0, 1);"
            )
            created = sql(
                f"SELECT id FROM tags WHERE name = '{part.replace(chr(39), chr(39)*2)}' LIMIT 1;"
            )
            new_ids.append(created.strip())

        # 把关联改到新标签上（已存在的关联跳过）
        rels = sql(f"SELECT article_id FROM article_tag_relation WHERE tag_id = {tag_id};")
        for rel in rels.split("\n"):
            rel = rel.strip()
            if not rel:
                continue
            for nid in new_ids:
                exists = sql(
                    "SELECT 1 FROM article_tag_relation "
                    f"WHERE article_id = {rel} AND tag_id = {nid} LIMIT 1;"
                )
                if not exists:
                    sql(
                        "INSERT INTO article_tag_relation (article_id, tag_id) "
                        f"VALUES ({rel}, {nid});"
                    )
        sql(f"DELETE FROM article_tag_relation WHERE tag_id = {tag_id};")
        sql(f"DELETE FROM tags WHERE id = {tag_id};")

    print("完成。当前标签：")
    print(sql("SELECT id, name FROM tags ORDER BY id;"))
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
