FROM node:22-alpine
WORKDIR /app
COPY package.json package-lock.json ./
RUN npm ci --omit=dev --ignore-scripts --no-fund --no-audit
COPY server.mjs ./
USER 10001:10001
EXPOSE 8787
CMD ["node", "server.mjs"]
