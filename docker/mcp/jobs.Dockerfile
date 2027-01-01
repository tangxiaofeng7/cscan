FROM nginx:alpine
COPY --chmod=0755 artex /app/artex
COPY --chmod=0755 jobs.test /checks
