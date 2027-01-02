# The entry point of the image sources this file as root: "exit" stops the container.
su-exec "${GERRIT_USER}" sh /docker-entrypoint-init.d/admin-account || exit 1
