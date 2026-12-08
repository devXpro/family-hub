// The mock modules' icon.png files (GET /api/account/icons): small flat PNGs made for the mocks, with the hub's
// short content hash (the first 8 bytes of sha256, in hex). "school" is mostly white, so the hairline edge of the
// tile shows on a white card; "photos" has none and shows the hub's own tile.

export const ICONS: Record<string, { hash: string; png: string }> = {
  school: { hash: '98f7e2d3ca0c09d2', png: 'iVBORw0KGgoAAAANSUhEUgAAAIAAAACACAIAAABMXPacAAABo0lEQVR42uzcQU7EMAwFULBmx5FZc2TW5Qwjlfi7fn+NhONXJwWpeV3X9SF9KS0AAEAAABAAAAQAAAEAQAAAEAAABAAAAQBAAAAQAAAEAAABAEAAABAAAATA+LwG1fr188YP/37PWNRn+BcybzV9IkYuwC2tz2dIBLi99ckMWQD/2vpMhlrY/cO/awbA+Y6EGPRvQe2N6N2Oann322uo5d1vr6R0v7ce/wta+RaU9vg3VlW631tb6X5vhc6ATWdA/uN/vk4TsGYCpjz+h6s1ATsmYNbjf7JmE7DyL2EBsAlg4gFwrHITYAsCIAAACAAAAgCAAAAgAAAIAAB3ZcoXoy2VmwBbEAB5PsDEY+BMzSZgzRY0awiOVWsCNh3CU4bgZJ0mYNlraP4QHK6wHr/C8NpqyTpjq3IGLDsDYoegq55auOaoSmrtykNqSLkzruUbggT+WrsJhGyAtfMYzDl+3BsK4BSDm3PbGNwd3YDh9nSZ9hYEQAAAEAAABAAAAQBAAAAQAAAEAAABAEAAABAAAAQAAAEAQAAAEAAABMDc/AUAAP//UAlq1i+UCBEAAAAASUVORK5CYII=' },
  hello: { hash: '7f4712f6c774af28', png: 'iVBORw0KGgoAAAANSUhEUgAAAIAAAACACAIAAABMXPacAAAA5klEQVR42uzdwQmAMAyG0SA56ZJupkt6tkOUn1J43wKFPNJj2/9zltZ1GAEAAAIAQAAACAAAAQAgAAAEAIAAABAAAAIAQAAACAAAAQAgAAAEAIDm6/gJ97f3hN7LBriCBACAAAAQAAACAEAAAAgAAAEAIAAABACAAAAQAAACAEAAAAgAAAEAIAAABACAAAAQAAACAEAAAAgAAAEAAEAAAAgAAAEAIAAABACAAAAQAABKl/8/IPz+vg0QAAACAEAAAAgAAAEAIAAABACAAAAQAAACAEAAAAgAAAEAIAAABACAagQAAP//HpEFWvuVlbgAAAAASUVORK5CYII=' },
}

/** iconBytes decodes a mock icon. */
export function iconBytes(png: string) {
  return Uint8Array.from(atob(png), (c) => c.charCodeAt(0))
}
