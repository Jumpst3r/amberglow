# Stage 1: Build frontend
FROM node:26-alpine@sha256:6bd9ab43c0ec0190ca7b2d193906cb8b7edf6e7f4afa43ddeccd6452710bffb5 AS build
WORKDIR /app
# Install exactly what package-lock.json pins, as CI does: a plain
# `npm install` resolves the ranges afresh, so a dependency release could
# change (or break) the image without any change here.
COPY package.json package-lock.json ./
RUN npm ci --no-audit --no-fund
COPY . .
RUN npm run build

# Stage 2: Serve the build with nginx
FROM nginx:alpine@sha256:fed7e14be83cbd2661a75cdc5b872d936cf155d46c327084d30b8df19ae88d72
COPY --from=build /app/dist /usr/share/nginx/html
# Copied as a template: the official nginx image's entrypoint runs envsubst on
# it at container startup, replacing the environment variables it names.
COPY nginx.conf.template /etc/nginx/templates/default.conf.template
# The API the proxy forwards /api to: the backend service in docker-compose.yml.
ENV BACKEND_HOST=backend:8080
EXPOSE 80
CMD ["nginx", "-g", "daemon off;"]
