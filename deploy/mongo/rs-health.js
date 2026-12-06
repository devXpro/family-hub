// The mongo service's health check: initiates the single-node replica set rs0 on the first start, then answers
// healthy only while this node is the writable primary. The member is named by the compose service, so the hub's
// replicaSet=rs0 connection finds it on fh-core wherever the stack lives. It signs in as root with the password from
// the container's environment, never from mongosh's command line, which other processes can read.
const pwd = process.env.MONGO_INITDB_ROOT_PASSWORD;
if (!pwd) {
  throw new Error('MONGO_INITDB_ROOT_PASSWORD is not set');
}
db.getSiblingDB('admin').auth('root', pwd);
try {
  rs.status();
} catch (e) {
  if (e.codeName !== 'NotYetInitialized') {
    throw e;
  }
  rs.initiate({ _id: 'rs0', members: [{ _id: 0, host: 'mongo:27017' }] });
}
if (!db.hello().isWritablePrimary) {
  quit(1);
}
