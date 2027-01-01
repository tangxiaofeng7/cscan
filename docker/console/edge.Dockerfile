FROM nginx:alpine
ARG COMMIT
LABEL org.opencontainers.image.revision=$COMMIT
COPY --chmod=0444 edge.conf /etc/nginx/nginx.conf
USER 101:101
