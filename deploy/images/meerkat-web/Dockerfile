FROM caddy:latest
COPY --from=site . /srv/site/
COPY apps/console/deploy/Caddyfile /etc/caddy/Caddyfile
COPY --chmod=0755 deploy/images/meerkat-web/entrypoint.sh /usr/local/bin/meerkat-entrypoint
ENV SITE_DIR=/srv/site \
    LISTEN=:8088 \
    CONFIG_DIR=/config \
    XDG_CONFIG_HOME=/var/lib/caddy/config
EXPOSE 8088
ENTRYPOINT ["/usr/local/bin/meerkat-entrypoint"]
