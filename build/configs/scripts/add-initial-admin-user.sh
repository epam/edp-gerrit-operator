# This script runs as root, so the refs and objects it pushed are root-owned.
# Gerrit 3.13+ writes auth tokens into the user branch, so the daemon needs
# ownership of everything under All-Users.git to take ref locks there.
trap 'chown -R \$(stat -c %u:%g /var/gerrit/review_site) /var/gerrit/review_site/git/All-Users.git' EXIT
rm -rf /tmp/git
mkdir -p /tmp/git
cp -r /var/gerrit/review_site/git/All-Users.git /tmp/git/.git
cd /tmp/git
# The external ID marks a complete account and must stay the last push.
# The steps after this check are only for an incomplete account.
if git ls-tree -r --name-only refs/meta/external-ids | tr -d / | grep -qx b54915000d281bb92f990131b8356c67fa065353; then
  exit 0
fi
git config core.bare false
git config --global user.email "admin@example.com"
git config --global user.name "Admin"
git checkout -q refs/meta/group-names
ADMIN_GROUP=\$(grep uuid \$(grep Administrator * | awk -F : '{print \$1}') | awk '{print \$3}')
ADMIN_GROUP_REF=\$(git show-ref | grep \$ADMIN_GROUP | awk '{print \$2}')
git checkout -q \$ADMIN_GROUP_REF
echo 1000000 > members
git add members
git commit -m \"Add Admin user to Administrators group\"
git remote add origin /var/gerrit/review_site/git/All-Users.git
git push origin HEAD:\$ADMIN_GROUP_REF || exit 1
rm -rf members
git rm members
# An account exists in Gerrit when its user branch exists.
cat << EOF > account.config
[account]
        fullName = admin
EOF
git add account.config
git commit -m \"Create Admin user\"
echo \$1 > authorized_keys
git add authorized_keys
git commit -m \"Add Admin user ssh key\"
git show-ref --verify -q refs/users/00/1000000 || git push origin HEAD:refs/users/00/1000000 || exit 1
git rm account.config authorized_keys
BLOB_ID=\$(echo '1000001' | git hash-object -w --stdin)
BLOB_H=\$(echo \$BLOB_ID | head -c2)
BLOB_L=\$(echo \$BLOB_ID | tail -c+3)
mkdir -p /var/gerrit/review_site/git/All-Users.git/objects/\$BLOB_H
cp .git/objects/\$BLOB_H/\$BLOB_L /var/gerrit/review_site/git/All-Users.git/objects/\$BLOB_H/\$BLOB_L
echo \$BLOB_ID > /var/gerrit/review_site/git/All-Users.git/refs/sequences/accounts || exit 1
cat << EOF >> b54915000d281bb92f990131b8356c67fa065353
[externalId \"username:admin\"]
        accountId = 1000000
        password = bcrypt:4:Tx3ksWeawlYm0uIh/HXw6w==:FWA2CWWI92yKHXKLMCy91Nfvk9leasFq
        email = admin@example.com
EOF
git add b54915000d281bb92f990131b8356c67fa065353
git commit -m \"Add Admin external user\"
git push origin HEAD:refs/meta/external-ids
