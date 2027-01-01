FROM scratch
COPY --chmod=0755 cscan-api artex-fixture /app/
COPY --chmod=0755 mcp.test /checks
COPY cscan.yaml /app/
