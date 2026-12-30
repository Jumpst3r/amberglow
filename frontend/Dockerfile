# Stage 1: Build frontend
FROM node:26-alpine@sha256:5f34ae846dc28d3666d2929d94301a3cf79ca946c36f467525ee869dfb171e33 AS build
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci
COPY . .
RUN npm run build

# Stage 2: Serve the build with nginx
FROM nginx:alpine@sha256:7fc0fb4af7bf006aeb31aea88069976060f8f0a0a86b667126742cc17f4e31ae
COPY --from=build /app/dist /usr/share/nginx/html
# Copied as a template: the official nginx image's entrypoint runs envsubst on
# it at container startup, replacing the environment variables it names.
COPY nginx.conf.template /etc/nginx/templates/default.conf.template
# The API the proxy forwards /api to: the backend service in docker-compose.yml.
ENV BACKEND_HOST=backend:8080
EXPOSE 80
CMD ["nginx", "-g", "daemon off;"]
