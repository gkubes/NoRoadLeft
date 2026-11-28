FROM --platform=$BUILDPLATFORM node:22-alpine AS build
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci
COPY . .
RUN npm run build

FROM nginxinc/nginx-unprivileged:stable-alpine
COPY --from=build /app/dist/ /usr/share/nginx/html/
COPY nginx.conf.template /etc/nginx/noroadleft.conf.template
COPY start-nginx.sh /usr/local/bin/start-noroadleft
ENV API_UPSTREAM=api:8080
ENTRYPOINT ["/bin/sh", "/usr/local/bin/start-noroadleft"]
