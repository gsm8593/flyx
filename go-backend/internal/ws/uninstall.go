package ws

// Historical offline uninstall records are deliberately retained but not
// dispatched. Old agents can otherwise remove unreported traffic data. The
// websocket entry point refuses unknown node secrets rather than sending a
// destructive command. Records need a separately designed audit/cancel flow.
