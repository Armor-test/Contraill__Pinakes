# MongoDB for Pinakes: the official image plus the keyfile entrypoint and the
# health check, so the app definition needs no inline shell (CasaOS rewrites
# definitions and drops Compose's `$$` escaping).
FROM mongo:8.0
COPY --chmod=0755 entrypoint.sh healthcheck.sh /pinakes/
ENTRYPOINT ["/pinakes/entrypoint.sh"]
CMD ["mongod", "--replSet", "rs0", "--bind_ip_all", "--keyFile", "/tmp/keyfile", "--wiredTigerCacheSizeGB", "0.25"]
