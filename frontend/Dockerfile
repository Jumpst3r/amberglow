# Stage 1: Build frontend
FROM node:26-alpine@sha256:6bd9ab43c0ec0190ca7b2d193906cb8b7edf6e7f4afa43ddeccd6452710bffb5 AS build
WORKDIR /app
COPY package.json ./
RUN npm install --legacy-peer-deps
COPY . .
RUN npm run build
# Copy PDF.js worker as .js to avoid .mjs MIME issues through Tailscale Serve
RUN cp $(find node_modules -path '*/pdfjs-dist/build/pdf.worker.min.mjs' | head -1) dist/pdf.worker.min.js

# Stage 2: Runtime with nginx only (Tailscale runs as a sidecar)
FROM nginx:alpine@sha256:fed7e14be83cbd2661a75cdc5b872d936cf155d46c327084d30b8df19ae88d72
COPY --from=build /app/dist /usr/share/nginx/html
# Copy as a template so the official nginx Docker entrypoint runs envsubst at
# container startup.  ACA injects CONTAINER_APP_ENV_DNS_SUFFIX automatically;
# the template uses it to build the full internal FQDN for the backend
# (ca-backend.internal.<suffix>), which is what ACA's ingress controller
# requires for intra-environment HTTP routing.
COPY nginx.conf.template /etc/nginx/templates/default.conf.template
EXPOSE 80
CMD ["nginx", "-g", "daemon off;"]
