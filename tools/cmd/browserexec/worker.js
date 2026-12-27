// This file is part of ffmpeg-go.
//
// ffmpeg-go is free software; you can redistribute it and/or
// modify it under the terms of the GNU Lesser General Public
// License as published by the Free Software Foundation; either
// version 2.1 of the License, or (at your option) any later version.
//
// ffmpeg-go is distributed in the hope that it will be useful,
// but WITHOUT ANY WARRANTY; without even the implied warranty of
// MERCHANTABILITY or FITNESS FOR A PARTICULAR PURPOSE.  See the GNU
// Lesser General Public License for more details.

// The worker runs a WebAssembly program. It gives the program a file system: new files are in memory, and the other files come
// from the server.
"use strict";

const constants = {O_RDONLY: 0, O_WRONLY: 1, O_RDWR: 2, O_CREAT: 0o100, O_EXCL: 0o200, O_TRUNC: 0o1000, O_APPEND: 0o2000, O_DIRECTORY: 0o200000};
const directoryMode = 0o40755, fileMode = 0o100644;

// failure returns an error with a code that Go knows.
//
// Parameters:
//   - code: the code, such as "ENOENT".
const failure = (code) => Object.assign(new Error(code), {code});

// resolve returns an absolute path without the parts "." and "..".
//
// Parameters:
//   - path: the path.
const resolve = (path) => {
	const parts = [];
	for (const part of (path.startsWith("/") ? path : `${directory}/${path}`).split("/")) {
		if (part === "..") {
			parts.pop();
		} else if (part !== "" && part !== ".") {
			parts.push(part);
		}
	}
	return "/" + parts.join("/");
};

// request sends a synchronous request, because a worker can wait for it.
//
// Parameters:
//   - method, address: the request.
//   - body: the data, or nothing.
const request = (method, address, body) => {
	const r = new XMLHttpRequest();
	r.open(method, address, false);
	r.responseType = "arraybuffer";
	r.send(body);
	return r;
};

let directory = "/";
const nodes = new Map([["/", {names: new Set(["tmp", "repository"])}], ["/tmp", {names: new Set()}]]); // A node has data or names.
const deleted = new Set();
const open = new Map();
let nextDescriptor = 3;

// find returns the node of a path. It gets the node from the server if it is not in memory.
//
// Parameters:
//   - path: the absolute path.
const find = (path) => {
	if (nodes.has(path)) {
		return nodes.get(path);
	}
	const r = deleted.has(path) ? {status: 404} : request("GET", "/file?path=" + encodeURIComponent(path));
	if (r.status !== 200) {
		throw failure("ENOENT");
	}
	const data = new Uint8Array(r.response);
	const isDirectory = r.getResponseHeader("Content-Type") === "application/json";
	const node = isDirectory ? {names: new Set(JSON.parse(new TextDecoder().decode(data)))} : {data, size: data.length};
	nodes.set(path, node);
	return node;
};

// split returns the parent directory of a path and the name in it.
//
// Parameters:
//   - path: the absolute path.
const split = (path) => {
	const end = path.lastIndexOf("/");
	return [path.slice(0, end) || "/", path.slice(end + 1)];
};

// add puts a node in the file system.
//
// Parameters:
//   - path: the absolute path.
//   - node: the node.
const add = (path, node) => {
	const [parent, name] = split(path);
	find(parent).names.add(name);
	nodes.set(path, node);
	deleted.delete(path);
	return node;
};

// remove deletes a node and returns it.
//
// Parameters:
//   - path: the absolute path.
const remove = (path) => {
	const node = find(path);
	if (node.names?.size > 0) {
		throw failure("ENOTEMPTY");
	}
	const [parent, name] = split(path);
	find(parent).names.delete(name);
	nodes.delete(path);
	deleted.add(path);
	return node;
};

// resize changes the size of a file.
//
// Parameters:
//   - node: the file.
//   - size: the number of bytes.
const resize = (node, size) => {
	if (size > node.data.length) {
		const larger = new Uint8Array(Math.max(size, 2 * node.data.length));
		larger.set(node.data.subarray(0, node.size));
		node.data = larger;
	} else if (size < node.size) {
		node.data.fill(0, size, node.size);
	}
	node.size = size;
};

// status returns the properties of a node.
//
// Parameters:
//   - node: the node.
const status = (node) => ({
	dev: 0, ino: 0, mode: node.names ? directoryMode : fileMode, nlink: 1, uid: 0, gid: 0, rdev: 0, size: node.size ?? 0,
	blksize: 4096, blocks: 0, atimeMs: 0, mtimeMs: 0, ctimeMs: 0, isDirectory: () => Boolean(node.names),
});

// operations has the functions of the file system. The result of a function goes to the callback of the program.
const operations = {
	open(path, flags) {
		path = resolve(path);
		let node;
		try {
			node = find(path);
		} catch (e) {
			if (!(flags & constants.O_CREAT)) {
				throw e;
			}
			node = add(path, {data: new Uint8Array(0), size: 0});
			flags &= ~constants.O_EXCL;
		}
		if (flags & constants.O_CREAT && flags & constants.O_EXCL) {
			throw failure("EEXIST");
		}
		if (flags & constants.O_TRUNC) {
			resize(node, 0);
		}
		open.set(nextDescriptor, {node, position: 0, append: Boolean(flags & constants.O_APPEND)});
		return nextDescriptor++;
	},
	close(fd) { open.delete(fd); },
	read(fd, buffer, offset, length, position) {
		const file = open.get(fd);
		if (!file) {
			return 0; // The standard input is empty.
		}
		const start = position ?? file.position;
		const part = file.node.data.subarray(Math.min(start, file.node.size), Math.min(start + length, file.node.size));
		buffer.set(part, offset);
		if (position === null) {
			file.position += part.length;
		}
		return part.length;
	},
	write(fd, buffer, offset, length, position) {
		const part = buffer.subarray(offset, offset + length);
		if (fd < 3) {
			return fs.writeSync(fd, part);
		}
		const file = open.get(fd);
		const start = file.append ? file.node.size : position ?? file.position;
		if (start + length > file.node.size) {
			resize(file.node, start + length);
		}
		file.node.data.set(part, start);
		if (position === null) {
			file.position = start + length;
		}
		return length;
	},
	fstat(fd) { return status(fd < 3 ? {size: 0} : open.get(fd).node); },
	stat(path) { return status(find(resolve(path))); },
	mkdir(path) {
		path = resolve(path);
		let found = true;
		try {
			find(path);
		} catch {
			found = false;
		}
		if (found) {
			throw failure("EEXIST");
		}
		add(path, {names: new Set()});
	},
	readdir(path) {
		const node = find(resolve(path));
		if (!node.names) {
			throw failure("ENOTDIR");
		}
		return [...node.names];
	},
	unlink(path) {
		path = resolve(path);
		if (find(path).names) {
			throw failure("EISDIR");
		}
		remove(path);
	},
	rmdir(path) {
		path = resolve(path);
		if (!find(path).names) {
			throw failure("ENOTDIR");
		}
		remove(path);
	},
	rename(from, to) { add(resolve(to), remove(resolve(from))); },
	ftruncate(fd, length) { resize(open.get(fd).node, length); },
	truncate(path, length) { resize(find(resolve(path)), length); },
	fsync() {}, chmod() {}, fchmod() {}, utimes() {}, chown() {}, fchown() {}, lchown() {},
	link() { throw failure("ENOSYS"); }, symlink() { throw failure("ENOSYS"); }, readlink() { throw failure("EINVAL"); },
};
operations.lstat = operations.stat;

globalThis.fs = {
	constants,
	writeSync(_, data) {
		request("POST", "/output", data.slice());
		return data.length;
	},
};
for (const [name, operation] of Object.entries(operations)) {
	fs[name] = (...values) => {
		const callback = values.pop();
		let result;
		try {
			result = operation(...values);
		} catch (e) {
			callback(e.code ? e : failure("EIO"));
			return;
		}
		callback(null, result);
	};
}
globalThis.path = {resolve: (...parts) => resolve(parts.join("/"))};
globalThis.process = {
	pid: 1, ppid: 0, getuid: () => 0, getgid: () => 0, geteuid: () => 0, getegid: () => 0, getgroups: () => [], umask: () => 0o22,
	cwd: () => directory,
	chdir(path) { directory = resolve(path); },
};

importScripts("/wasm_exec.js");

// start runs the program and sends its exit code.
const start = async () => {
	const setup = await (await fetch("/setup.json")).json();
	directory = setup.directory;
	const go = new Go();
	go.argv = setup.args;
	go.env = setup.env;
	let code = 0;
	go.exit = (value) => { code = value; };
	const {instance} = await WebAssembly.instantiateStreaming(fetch("/program.wasm"), go.importObject);
	await go.run(instance);
	self.onerror = () => true; // A function of the program can still get a call, which has no effect.
	request("POST", `/exit?code=${code}`);
};

start().catch((e) => {
	request("POST", "/output", `browserexec: ${e.stack ?? e}\n`);
	request("POST", "/exit?code=2");
});
