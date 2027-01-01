# shellcheck shell=bash
# Sets up a small script that works in this shell but not in cron.
mkdir -p ~/bin /opt/pg/bin
printf '#!/bin/sh\necho "-- dump"\n' > /opt/pg/bin/pg_dump
printf '#!/bin/sh\nset -e\npg_dump > /dev/null\necho "backup done"\n' > ~/backup.sh
chmod +x /opt/pg/bin/pg_dump ~/backup.sh
export PATH="/usr/local/bin:/usr/bin:/bin:/opt/pg/bin" EDITOR=vim PAGER=less PS1='$ '
cd ~ && clear
