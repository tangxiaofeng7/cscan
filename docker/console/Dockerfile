FROM scratch
ARG COMMIT
LABEL org.opencontainers.image.revision=$COMMIT
COPY --chmod=0555 console /console
COPY web/ /web/
USER 65532:65532
EXPOSE 8080
ENTRYPOINT ["/console"]
