FROM ubuntu:24.04

RUN apt-get update \
    && apt-get install --no-install-recommends -y ca-certificates \
    && rm -rf /var/lib/apt/lists/*

COPY bin/telegram-notifications-api /usr/local/bin/
COPY bin/telegram-notifications-migrate /usr/local/bin/
COPY bin/telegram-notifications-worker /usr/local/bin/
COPY bin/telegram-notifications-retention /usr/local/bin/
COPY bin/run-worker-loop.sh /usr/local/bin/

USER 10001:10001
EXPOSE 8080
CMD ["telegram-notifications-api"]
