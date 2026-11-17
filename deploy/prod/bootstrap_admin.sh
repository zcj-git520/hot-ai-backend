#!/usr/bin/env bash
# 创建管理员账号（注册接口需要邮箱验证码，这里直接写库）
# bcrypt cost = 10，与 Go 侧 passwordutil.HashPassword（bcrypt.DefaultCost）一致
set -euo pipefail

DB=hot_ai
UV=/home/ubuntu/.local/bin/uv
EMAIL="${1:-admin@hotai.local}"
PASSWORD="${2:-}"
NICKNAME="${3:-管理员}"

if [ -z "$PASSWORD" ]; then
  PASSWORD="$(head -c 24 /dev/urandom | base64 | tr -d '/+=' | head -c 16)Aa1!"
fi

echo "==> 生成 bcrypt 哈希"
HASH="$(cd /tmp && "$UV" run --quiet --with bcrypt python -c "
import bcrypt, sys
print(bcrypt.hashpw(sys.argv[1].encode(), bcrypt.gensalt(10)).decode())
" "$PASSWORD")"

echo "==> 写入管理员用户"
sudo -n mysql "$DB" -e "
INSERT INTO users (id, email, password_hash, nickname, status, email_verified, is_member, member_expire_at)
VALUES (UUID(), '$EMAIL', '$HASH', '$NICKNAME', 'active', 1, 1, '2099-12-31 23:59:59')
ON DUPLICATE KEY UPDATE password_hash=VALUES(password_hash), nickname=VALUES(nickname),
                        is_member=1, member_expire_at='2099-12-31 23:59:59', status='active';

INSERT IGNORE INTO user_roles (user_id, role_id)
SELECT u.id, 'role_admin' FROM users u WHERE u.email = '$EMAIL';
"

echo "==> 结果"
sudo -n mysql "$DB" -e "
SELECT u.id, u.email, u.nickname, u.status, u.is_member, u.member_expire_at,
       GROUP_CONCAT(r.name) AS roles
FROM users u
LEFT JOIN user_roles ur ON ur.user_id = u.id
LEFT JOIN roles r ON r.id = ur.role_id
WHERE u.email = '$EMAIL'
GROUP BY u.id, u.email, u.nickname, u.status, u.is_member, u.member_expire_at;"

echo
echo "管理员账号已就绪"
echo "  邮箱: $EMAIL"
echo "  密码: $PASSWORD"
echo "  提示: 请登录后立即修改密码"
