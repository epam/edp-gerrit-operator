set -e
# This script runs as root. The Gerrit daemon needs ownership of the repository to take ref locks in it,
# and git config replaces gerrit.config with a new file.
trap 'chown -R \$(stat -c %u:%g /var/gerrit/review_site) /var/gerrit/review_site/git/All-Projects.git /var/gerrit/review_site/etc/gerrit.config' EXIT
rm -rf /tmp/all-projects
mkdir -p /tmp/all-projects
cp -r /var/gerrit/review_site/git/All-Projects.git /tmp/all-projects/.git
cd /tmp/all-projects
git config core.bare false
git config --global user.email \"admin@example.com\"
git config --global user.name \"Admin\"
git checkout -q refs/meta/config
printf \"\$1\" > project.config

touch groups
set_group() {
  awk -F '\\t' -v name=\"\$2\" '\$2 != name' groups > .git/groups
  mv .git/groups groups
  printf \"\$1\\t\$2\\n\" >> groups
}
set_group global:Change-Owner \"Change Owner\"
set_group \"\$2\" \"Continuous Integration Tools\"
set_group \"\$3\" \"Project Bootstrappers\"
set_group \"\$4\" \"Developers\"
set_group \"\$5\" \"ReadOnly\"

cat << EOF > \"webhooks.config\"
[remote \"changemerged\"]
  url = http://el-edp-gerrit:8080
  event = change-merged

[remote \"patchsetcreated\"]
  url = http://el-edp-gerrit:8080
  event = patchset-created

[remote \"commentadded\"]
  url = http://el-edp-gerrit:8080
  event = comment-added
EOF

git add .
git diff --cached --quiet || git commit -q -m \"Uploaded KRCI Gerrit config\"
git push -q /var/gerrit/review_site/git/All-Projects.git HEAD:refs/meta/config
git config -f /var/gerrit/review_site/etc/gerrit.config auth.trustedOpenID '^.*\$'
