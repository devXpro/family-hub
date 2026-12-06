// Runs once, on the first start of an empty data/mongo (the mongo image's /docker-entrypoint-initdb.d), after the
// image has made the root user: creates the hub's own user, allowed to read and write its database only.
const pwd = process.env.FH_MONGO_HUB_PASSWORD;
if (!pwd) {
  throw new Error('FH_MONGO_HUB_PASSWORD is not set');
}
db.getSiblingDB('familyhub').createUser({
  user: 'hub',
  pwd: pwd,
  roles: [{ role: 'readWrite', db: 'familyhub' }],
});
