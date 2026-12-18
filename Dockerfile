FROM alpine:3.21
RUN apk add --no-cache ca-certificates
RUN addgroup -g 1000 budget && adduser -u 1000 -G budget -s /bin/sh -D budget
ARG TARGETARCH
COPY dist/budget-core-linux-${TARGETARCH:-amd64} /usr/local/bin/budget-core
RUN chmod +x /usr/local/bin/budget-core
USER 1000:1000
ENTRYPOINT ["budget-core"]
