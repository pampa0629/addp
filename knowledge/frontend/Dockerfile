ARG NODE_VERSION
FROM localhost:5001/node:${NODE_VERSION}-alpine AS builder
WORKDIR /app
COPY knowledge/frontend/package.json knowledge/frontend/package-lock.json ./
RUN npm ci
COPY common-frontend /common-frontend
RUN ln -s /app/node_modules /common-frontend/node_modules
COPY knowledge/frontend/index.html knowledge/frontend/vite.config.js ./
COPY knowledge/frontend/src ./src
RUN npm run build
FROM localhost:5001/nginx:alpine
COPY --from=builder /app/dist /usr/share/nginx/html
COPY knowledge/frontend/nginx.conf /etc/nginx/conf.d/default.conf
EXPOSE 80
CMD ["nginx", "-g", "daemon off;"]
