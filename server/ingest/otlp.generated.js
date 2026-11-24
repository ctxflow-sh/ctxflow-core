/*eslint-disable block-scoped-var, id-length, no-control-regex, no-magic-numbers, no-mixed-operators, no-prototype-builtins, no-redeclare, no-shadow, no-var, sort-vars, default-case, jsdoc/require-param*/
import $protobuf from "protobufjs/minimal.js";

// Common aliases
const $Reader = $protobuf.Reader, $Writer = $protobuf.Writer, $util = $protobuf.util;
const $Object = $util.global.Object, $undefined = $util.global.undefined, $Error = $util.global.Error, $RangeError = $util.global.RangeError, $TypeError = $util.global.TypeError, $String = $util.global.String, $Boolean = $util.global.Boolean, $parseInt = $util.global.parseInt, $Number = $util.global.Number, $BigInt = $util.global.BigInt, $isFinite = $util.global.isFinite, $Array = $util.global.Array;

// Exported root namespace
const $root = $protobuf.roots["default"] || ($protobuf.roots["default"] = {});

export const otlp = $root.otlp = (() => {

    /**
     * Namespace otlp.
     * @exports otlp
     * @namespace
     */
    const otlp = {};

    otlp.AnyValue = (function() {

        /**
         * Properties of an AnyValue.
         * @typedef {Object} otlp.AnyValue.$Properties
         * @property {string|null} [stringValue] AnyValue stringValue
         * @property {boolean|null} [boolValue] AnyValue boolValue
         * @property {number|Long|null} [intValue] AnyValue intValue
         * @property {number|null} [doubleValue] AnyValue doubleValue
         * @property {otlp.ArrayValue.$Properties|null} [arrayValue] AnyValue arrayValue
         * @property {otlp.KeyValueList.$Properties|null} [kvlistValue] AnyValue kvlistValue
         * @property {Uint8Array|null} [bytesValue] AnyValue bytesValue
         * @property {"stringValue"|"boolValue"|"intValue"|"doubleValue"|"arrayValue"|"kvlistValue"|"bytesValue"} [value] AnyValue value
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */

        /**
         * Properties of an AnyValue.
         * @memberof otlp
         * @interface IAnyValue
         * @augments otlp.AnyValue.$Properties
         * @deprecated Use otlp.AnyValue.$Properties instead.
         */

        /**
         * Narrowed shape of an AnyValue.
         * @typedef {{
         *   stringValue?: string|null;
         *   boolValue?: boolean|null;
         *   intValue?: number|Long|null;
         *   doubleValue?: number|null;
         *   arrayValue?: otlp.ArrayValue.$Shape|null;
         *   kvlistValue?: otlp.KeyValueList.$Shape|null;
         *   bytesValue?: Uint8Array|null;
         *   $unknowns?: Array.<Uint8Array>;
         * } & (
         *   ({ value?: undefined; stringValue?: null; boolValue?: null; intValue?: null; doubleValue?: null; arrayValue?: null; kvlistValue?: null; bytesValue?: null }|{ value?: "stringValue"; stringValue: string; boolValue?: null; intValue?: null; doubleValue?: null; arrayValue?: null; kvlistValue?: null; bytesValue?: null }|{ value?: "boolValue"; stringValue?: null; boolValue: boolean; intValue?: null; doubleValue?: null; arrayValue?: null; kvlistValue?: null; bytesValue?: null }|{ value?: "intValue"; stringValue?: null; boolValue?: null; intValue: number|Long; doubleValue?: null; arrayValue?: null; kvlistValue?: null; bytesValue?: null }|{ value?: "doubleValue"; stringValue?: null; boolValue?: null; intValue?: null; doubleValue: number; arrayValue?: null; kvlistValue?: null; bytesValue?: null }|{ value?: "arrayValue"; stringValue?: null; boolValue?: null; intValue?: null; doubleValue?: null; arrayValue: otlp.ArrayValue.$Shape; kvlistValue?: null; bytesValue?: null }|{ value?: "kvlistValue"; stringValue?: null; boolValue?: null; intValue?: null; doubleValue?: null; arrayValue?: null; kvlistValue: otlp.KeyValueList.$Shape; bytesValue?: null }|{ value?: "bytesValue"; stringValue?: null; boolValue?: null; intValue?: null; doubleValue?: null; arrayValue?: null; kvlistValue?: null; bytesValue: Uint8Array })
         * )} otlp.AnyValue.$Shape
         */

        /**
         * Constructs a new AnyValue.
         * @memberof otlp
         * @classdesc Represents an AnyValue.
         * @constructor
         * @param {otlp.AnyValue.$Properties=} [properties] Properties to set
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */
        const AnyValue = function (properties) {
            if (properties)
                for (let keys = $Object.keys(properties), i = 0; i < keys.length; ++i)
                    if (properties[keys[i]] != null && keys[i] !== "__proto__")
                        this[keys[i]] = properties[keys[i]];
        };

        /**
         * AnyValue stringValue.
         * @member {string|null|undefined} stringValue
         * @memberof otlp.AnyValue
         * @instance
         */
        AnyValue.prototype.stringValue = null;

        /**
         * AnyValue boolValue.
         * @member {boolean|null|undefined} boolValue
         * @memberof otlp.AnyValue
         * @instance
         */
        AnyValue.prototype.boolValue = null;

        /**
         * AnyValue intValue.
         * @member {number|Long|null|undefined} intValue
         * @memberof otlp.AnyValue
         * @instance
         */
        AnyValue.prototype.intValue = null;

        /**
         * AnyValue doubleValue.
         * @member {number|null|undefined} doubleValue
         * @memberof otlp.AnyValue
         * @instance
         */
        AnyValue.prototype.doubleValue = null;

        /**
         * AnyValue arrayValue.
         * @member {otlp.ArrayValue.$Properties|null|undefined} arrayValue
         * @memberof otlp.AnyValue
         * @instance
         */
        AnyValue.prototype.arrayValue = null;

        /**
         * AnyValue kvlistValue.
         * @member {otlp.KeyValueList.$Properties|null|undefined} kvlistValue
         * @memberof otlp.AnyValue
         * @instance
         */
        AnyValue.prototype.kvlistValue = null;

        /**
         * AnyValue bytesValue.
         * @member {Uint8Array|null|undefined} bytesValue
         * @memberof otlp.AnyValue
         * @instance
         */
        AnyValue.prototype.bytesValue = null;

        // OneOf field names bound to virtual getters and setters
        let $oneOfFields;

        /**
         * AnyValue value.
         * @member {"stringValue"|"boolValue"|"intValue"|"doubleValue"|"arrayValue"|"kvlistValue"|"bytesValue"|undefined} value
         * @memberof otlp.AnyValue
         * @instance
         */
        $Object.defineProperty(AnyValue.prototype, "value", {
            get: $util.oneOfGetter($oneOfFields = ["stringValue", "boolValue", "intValue", "doubleValue", "arrayValue", "kvlistValue", "bytesValue"]),
            set: $util.oneOfSetter($oneOfFields)
        });

        /**
         * Encodes the specified AnyValue message. Does not implicitly {@link otlp.AnyValue.verify|verify} messages.
         * @function encode
         * @memberof otlp.AnyValue
         * @static
         * @param {otlp.AnyValue.$Properties} message AnyValue message or plain object to encode
         * @param {$protobuf.Writer} [writer] Writer to encode to
         * @returns {$protobuf.Writer} Writer
         */
        AnyValue.encode = function (message, writer, _depth) {
            if (!writer)
                writer = $Writer.create();
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            if (message.stringValue != null && $Object.hasOwnProperty.call(message, "stringValue"))
                writer.uint32(/* id 1, wireType 2 =*/10).string(message.stringValue);
            if (message.boolValue != null && $Object.hasOwnProperty.call(message, "boolValue"))
                writer.uint32(/* id 2, wireType 0 =*/16).bool(message.boolValue);
            if (message.intValue != null && $Object.hasOwnProperty.call(message, "intValue"))
                writer.uint32(/* id 3, wireType 0 =*/24).int64(message.intValue);
            if (message.doubleValue != null && $Object.hasOwnProperty.call(message, "doubleValue"))
                writer.uint32(/* id 4, wireType 1 =*/33).double(message.doubleValue);
            if (message.arrayValue != null && $Object.hasOwnProperty.call(message, "arrayValue"))
                $root.otlp.ArrayValue.encode(message.arrayValue, writer.uint32(/* id 5, wireType 2 =*/42).fork(), _depth + 1).ldelim();
            if (message.kvlistValue != null && $Object.hasOwnProperty.call(message, "kvlistValue"))
                $root.otlp.KeyValueList.encode(message.kvlistValue, writer.uint32(/* id 6, wireType 2 =*/50).fork(), _depth + 1).ldelim();
            if (message.bytesValue != null && $Object.hasOwnProperty.call(message, "bytesValue"))
                writer.uint32(/* id 7, wireType 2 =*/58).bytes(message.bytesValue);
            if (message.$unknowns != null && $Object.hasOwnProperty.call(message, "$unknowns"))
                for (let i = 0; i < message.$unknowns.length; ++i)
                    writer.raw(message.$unknowns[i]);
            return writer;
        };

        /**
         * Decodes an AnyValue message from the specified reader or buffer.
         * @function decode
         * @memberof otlp.AnyValue
         * @static
         * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
         * @param {number} [length] Message length if known beforehand
         * @returns {otlp.AnyValue & otlp.AnyValue.$Shape} AnyValue
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        AnyValue.decode = function (reader, length, _end, _depth, _target) {
            if (!(reader instanceof $Reader))
                reader = $Reader.create(reader);
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $Reader.recursionLimit)
                throw $Error("max depth exceeded");
            let end, message;
            if (length === $undefined)
                end = reader.len;
            else {
                end = reader.pos + length;
                if (end > reader.len)
                    throw $RangeError("index out of range");
                length = reader.len;
                reader.len = end;
            }
            message = _target || new $root.otlp.AnyValue();
            while (reader.pos < end) {
                let start = reader.pos;
                let tag = reader.tag();
                if (tag === _end) {
                    _end = $undefined;
                    break;
                }
                let wireType = tag & 7;
                switch (tag >>>= 3) {
                case 1: {
                        if (wireType !== 2)
                            break;
                        message.stringValue = reader.stringVerify();
                        message.value = "stringValue";
                        continue;
                    }
                case 2: {
                        if (wireType !== 0)
                            break;
                        message.boolValue = reader.bool();
                        message.value = "boolValue";
                        continue;
                    }
                case 3: {
                        if (wireType !== 0)
                            break;
                        message.intValue = reader.int64();
                        message.value = "intValue";
                        continue;
                    }
                case 4: {
                        if (wireType !== 1)
                            break;
                        message.doubleValue = reader.double();
                        message.value = "doubleValue";
                        continue;
                    }
                case 5: {
                        if (wireType !== 2)
                            break;
                        message.arrayValue = $root.otlp.ArrayValue.decode(reader, reader.size(), $undefined, _depth + 1, message.arrayValue);
                        message.value = "arrayValue";
                        continue;
                    }
                case 6: {
                        if (wireType !== 2)
                            break;
                        message.kvlistValue = $root.otlp.KeyValueList.decode(reader, reader.size(), $undefined, _depth + 1, message.kvlistValue);
                        message.value = "kvlistValue";
                        continue;
                    }
                case 7: {
                        if (wireType !== 2)
                            break;
                        message.bytesValue = reader.bytes();
                        message.value = "bytesValue";
                        continue;
                    }
                }
                reader.skipType(wireType, _depth, tag);
                if (!reader.discardUnknown) {
                    $util.makeProp(message, "$unknowns", false);
                    (message.$unknowns || (message.$unknowns = [])).push(reader.raw(start, reader.pos));
                }
            }
            if (length !== $undefined) {
                if (reader.pos !== end)
                    throw $RangeError("index out of range");
                reader.len = length;
            }
            if (_end !== $undefined)
                throw $Error("missing end group");
            return message;
        };

        /**
         * Creates an AnyValue message from a plain object. Also converts values to their respective internal types.
         * @function fromObject
         * @memberof otlp.AnyValue
         * @static
         * @param {Object.<string,*>} object Plain object
         * @returns {otlp.AnyValue} AnyValue
         */
        AnyValue.fromObject = function (object, _depth) {
            if (object instanceof $root.otlp.AnyValue)
                return object;
            if (!$util.isObject(object))
                throw $TypeError(".otlp.AnyValue: object expected");
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let message = new $root.otlp.AnyValue();
            if (object.stringValue != null)
                message.stringValue = $String(object.stringValue);
            if (object.boolValue != null)
                message.boolValue = $Boolean(object.boolValue);
            if (object.intValue != null)
                if ($util.Long)
                    message.intValue = $util.Long.fromValue(object.intValue, false);
                else if (typeof object.intValue === "string")
                    message.intValue = $parseInt(object.intValue, 10);
                else if (typeof object.intValue === "number")
                    message.intValue = object.intValue;
                else if (typeof object.intValue === "object")
                    message.intValue = new $util.LongBits(object.intValue.low >>> 0, object.intValue.high >>> 0).toNumber();
            if (object.doubleValue != null)
                message.doubleValue = $Number(object.doubleValue);
            if (object.arrayValue != null) {
                if (!$util.isObject(object.arrayValue))
                    throw $TypeError(".otlp.AnyValue.arrayValue: object expected");
                message.arrayValue = $root.otlp.ArrayValue.fromObject(object.arrayValue, _depth + 1);
            }
            if (object.kvlistValue != null) {
                if (!$util.isObject(object.kvlistValue))
                    throw $TypeError(".otlp.AnyValue.kvlistValue: object expected");
                message.kvlistValue = $root.otlp.KeyValueList.fromObject(object.kvlistValue, _depth + 1);
            }
            if (object.bytesValue != null)
                if (typeof object.bytesValue === "string")
                    $util.base64.decode(object.bytesValue, message.bytesValue = $util.newBuffer($util.base64.length(object.bytesValue)), 0);
                else if (object.bytesValue.length >= 0)
                    message.bytesValue = object.bytesValue;
            return message;
        };

        /**
         * Creates a plain object from an AnyValue message. Also converts values to other types if specified.
         * @function toObject
         * @memberof otlp.AnyValue
         * @static
         * @param {otlp.AnyValue} message AnyValue
         * @param {$protobuf.IConversionOptions} [options] Conversion options
         * @returns {Object.<string,*>} Plain object
         */
        AnyValue.toObject = function (message, options, _depth) {
            if (!options)
                options = {};
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let object = {};
            if (message.stringValue != null && $Object.hasOwnProperty.call(message, "stringValue")) {
                object.stringValue = message.stringValue;
                if (options.oneofs)
                    object.value = "stringValue";
            }
            if (message.boolValue != null && $Object.hasOwnProperty.call(message, "boolValue")) {
                object.boolValue = message.boolValue;
                if (options.oneofs)
                    object.value = "boolValue";
            }
            if (message.intValue != null && $Object.hasOwnProperty.call(message, "intValue")) {
                if (typeof $BigInt !== "undefined" && options.longs === $BigInt)
                    object.intValue = typeof message.intValue === "number" ? $BigInt(message.intValue) : $util.Long.fromBits(message.intValue.low >>> 0, message.intValue.high >>> 0, false).toBigInt();
                else if (typeof message.intValue === "number")
                    object.intValue = options.longs === $String ? $String(message.intValue) : message.intValue;
                else
                    object.intValue = options.longs === $String ? $util.Long.prototype.toString.call(message.intValue) : options.longs === $Number ? new $util.LongBits(message.intValue.low >>> 0, message.intValue.high >>> 0).toNumber() : message.intValue;
                if (options.oneofs)
                    object.value = "intValue";
            }
            if (message.doubleValue != null && $Object.hasOwnProperty.call(message, "doubleValue")) {
                object.doubleValue = options.json && !$isFinite(message.doubleValue) ? $String(message.doubleValue) : message.doubleValue;
                if (options.oneofs)
                    object.value = "doubleValue";
            }
            if (message.arrayValue != null && $Object.hasOwnProperty.call(message, "arrayValue")) {
                object.arrayValue = $root.otlp.ArrayValue.toObject(message.arrayValue, options, _depth + 1);
                if (options.oneofs)
                    object.value = "arrayValue";
            }
            if (message.kvlistValue != null && $Object.hasOwnProperty.call(message, "kvlistValue")) {
                object.kvlistValue = $root.otlp.KeyValueList.toObject(message.kvlistValue, options, _depth + 1);
                if (options.oneofs)
                    object.value = "kvlistValue";
            }
            if (message.bytesValue != null && $Object.hasOwnProperty.call(message, "bytesValue")) {
                object.bytesValue = options.bytes === $String ? $util.base64.encode(message.bytesValue, 0, message.bytesValue.length) : options.bytes === $Array ? $Array.prototype.slice.call(message.bytesValue) : message.bytesValue;
                if (options.oneofs)
                    object.value = "bytesValue";
            }
            return object;
        };

        /**
         * Converts this AnyValue to JSON.
         * @function toJSON
         * @memberof otlp.AnyValue
         * @instance
         * @returns {Object.<string,*>} JSON object
         */
        AnyValue.prototype.toJSON = function() {
            return AnyValue.toObject(this, $protobuf.util.toJSONOptions);
        };

        /**
         * Gets the type url for AnyValue
         * @function getTypeUrl
         * @memberof otlp.AnyValue
         * @static
         * @param {string} [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns {string} The type url
         */
        AnyValue.getTypeUrl = function(prefix) {
            if (prefix === $undefined)
                prefix = "type.googleapis.com";
            return prefix + "/otlp.AnyValue";
        };

        return AnyValue;
    })();

    otlp.ArrayValue = (function() {

        /**
         * Properties of an ArrayValue.
         * @typedef {Object} otlp.ArrayValue.$Properties
         * @property {Array.<otlp.AnyValue.$Properties>|null} [values] ArrayValue values
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */

        /**
         * Properties of an ArrayValue.
         * @memberof otlp
         * @interface IArrayValue
         * @augments otlp.ArrayValue.$Properties
         * @deprecated Use otlp.ArrayValue.$Properties instead.
         */

        /**
         * Shape of an ArrayValue.
         * @typedef {{
         *   values?: Array.<otlp.AnyValue.$Shape>|null;
         *   $unknowns?: Array.<Uint8Array>;
         * }} otlp.ArrayValue.$Shape
         */

        /**
         * Constructs a new ArrayValue.
         * @memberof otlp
         * @classdesc Represents an ArrayValue.
         * @constructor
         * @param {otlp.ArrayValue.$Properties=} [properties] Properties to set
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */
        const ArrayValue = function (properties) {
            this.values = [];
            if (properties)
                for (let keys = $Object.keys(properties), i = 0; i < keys.length; ++i)
                    if (properties[keys[i]] != null && keys[i] !== "__proto__")
                        this[keys[i]] = properties[keys[i]];
        };

        /**
         * ArrayValue values.
         * @member {Array.<otlp.AnyValue.$Properties>} values
         * @memberof otlp.ArrayValue
         * @instance
         */
        ArrayValue.prototype.values = $util.emptyArray;

        /**
         * Encodes the specified ArrayValue message. Does not implicitly {@link otlp.ArrayValue.verify|verify} messages.
         * @function encode
         * @memberof otlp.ArrayValue
         * @static
         * @param {otlp.ArrayValue.$Properties} message ArrayValue message or plain object to encode
         * @param {$protobuf.Writer} [writer] Writer to encode to
         * @returns {$protobuf.Writer} Writer
         */
        ArrayValue.encode = function (message, writer, _depth) {
            if (!writer)
                writer = $Writer.create();
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            if (message.values != null && message.values.length)
                for (let i = 0; i < message.values.length; ++i)
                    $root.otlp.AnyValue.encode(message.values[i], writer.uint32(/* id 1, wireType 2 =*/10).fork(), _depth + 1).ldelim();
            if (message.$unknowns != null && $Object.hasOwnProperty.call(message, "$unknowns"))
                for (let i = 0; i < message.$unknowns.length; ++i)
                    writer.raw(message.$unknowns[i]);
            return writer;
        };

        /**
         * Decodes an ArrayValue message from the specified reader or buffer.
         * @function decode
         * @memberof otlp.ArrayValue
         * @static
         * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
         * @param {number} [length] Message length if known beforehand
         * @returns {otlp.ArrayValue & otlp.ArrayValue.$Shape} ArrayValue
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        ArrayValue.decode = function (reader, length, _end, _depth, _target) {
            if (!(reader instanceof $Reader))
                reader = $Reader.create(reader);
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $Reader.recursionLimit)
                throw $Error("max depth exceeded");
            let end, message;
            if (length === $undefined)
                end = reader.len;
            else {
                end = reader.pos + length;
                if (end > reader.len)
                    throw $RangeError("index out of range");
                length = reader.len;
                reader.len = end;
            }
            message = _target || new $root.otlp.ArrayValue();
            while (reader.pos < end) {
                let start = reader.pos;
                let tag = reader.tag();
                if (tag === _end) {
                    _end = $undefined;
                    break;
                }
                let wireType = tag & 7;
                switch (tag >>>= 3) {
                case 1: {
                        if (wireType !== 2)
                            break;
                        if (!(message.values && message.values.length))
                            message.values = [];
                        message.values.push($root.otlp.AnyValue.decode(reader, reader.size(), $undefined, _depth + 1));
                        continue;
                    }
                }
                reader.skipType(wireType, _depth, tag);
                if (!reader.discardUnknown) {
                    $util.makeProp(message, "$unknowns", false);
                    (message.$unknowns || (message.$unknowns = [])).push(reader.raw(start, reader.pos));
                }
            }
            if (length !== $undefined) {
                if (reader.pos !== end)
                    throw $RangeError("index out of range");
                reader.len = length;
            }
            if (_end !== $undefined)
                throw $Error("missing end group");
            return message;
        };

        /**
         * Creates an ArrayValue message from a plain object. Also converts values to their respective internal types.
         * @function fromObject
         * @memberof otlp.ArrayValue
         * @static
         * @param {Object.<string,*>} object Plain object
         * @returns {otlp.ArrayValue} ArrayValue
         */
        ArrayValue.fromObject = function (object, _depth) {
            if (object instanceof $root.otlp.ArrayValue)
                return object;
            if (!$util.isObject(object))
                throw $TypeError(".otlp.ArrayValue: object expected");
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let message = new $root.otlp.ArrayValue();
            if (object.values) {
                if (!$Array.isArray(object.values))
                    throw $TypeError(".otlp.ArrayValue.values: array expected");
                message.values = $Array(object.values.length);
                for (let i = 0; i < object.values.length; ++i) {
                    if (!$util.isObject(object.values[i]))
                        throw $TypeError(".otlp.ArrayValue.values: object expected");
                    message.values[i] = $root.otlp.AnyValue.fromObject(object.values[i], _depth + 1);
                }
            }
            return message;
        };

        /**
         * Creates a plain object from an ArrayValue message. Also converts values to other types if specified.
         * @function toObject
         * @memberof otlp.ArrayValue
         * @static
         * @param {otlp.ArrayValue} message ArrayValue
         * @param {$protobuf.IConversionOptions} [options] Conversion options
         * @returns {Object.<string,*>} Plain object
         */
        ArrayValue.toObject = function (message, options, _depth) {
            if (!options)
                options = {};
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let object = {};
            if (options.arrays || options.defaults)
                object.values = [];
            if (message.values && message.values.length) {
                object.values = $Array(message.values.length);
                for (let j = 0; j < message.values.length; ++j)
                    object.values[j] = $root.otlp.AnyValue.toObject(message.values[j], options, _depth + 1);
            }
            return object;
        };

        /**
         * Converts this ArrayValue to JSON.
         * @function toJSON
         * @memberof otlp.ArrayValue
         * @instance
         * @returns {Object.<string,*>} JSON object
         */
        ArrayValue.prototype.toJSON = function() {
            return ArrayValue.toObject(this, $protobuf.util.toJSONOptions);
        };

        /**
         * Gets the type url for ArrayValue
         * @function getTypeUrl
         * @memberof otlp.ArrayValue
         * @static
         * @param {string} [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns {string} The type url
         */
        ArrayValue.getTypeUrl = function(prefix) {
            if (prefix === $undefined)
                prefix = "type.googleapis.com";
            return prefix + "/otlp.ArrayValue";
        };

        return ArrayValue;
    })();

    otlp.KeyValueList = (function() {

        /**
         * Properties of a KeyValueList.
         * @typedef {Object} otlp.KeyValueList.$Properties
         * @property {Array.<otlp.KeyValue.$Properties>|null} [values] KeyValueList values
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */

        /**
         * Properties of a KeyValueList.
         * @memberof otlp
         * @interface IKeyValueList
         * @augments otlp.KeyValueList.$Properties
         * @deprecated Use otlp.KeyValueList.$Properties instead.
         */

        /**
         * Shape of a KeyValueList.
         * @typedef {{
         *   values?: Array.<otlp.KeyValue.$Shape>|null;
         *   $unknowns?: Array.<Uint8Array>;
         * }} otlp.KeyValueList.$Shape
         */

        /**
         * Constructs a new KeyValueList.
         * @memberof otlp
         * @classdesc Represents a KeyValueList.
         * @constructor
         * @param {otlp.KeyValueList.$Properties=} [properties] Properties to set
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */
        const KeyValueList = function (properties) {
            this.values = [];
            if (properties)
                for (let keys = $Object.keys(properties), i = 0; i < keys.length; ++i)
                    if (properties[keys[i]] != null && keys[i] !== "__proto__")
                        this[keys[i]] = properties[keys[i]];
        };

        /**
         * KeyValueList values.
         * @member {Array.<otlp.KeyValue.$Properties>} values
         * @memberof otlp.KeyValueList
         * @instance
         */
        KeyValueList.prototype.values = $util.emptyArray;

        /**
         * Encodes the specified KeyValueList message. Does not implicitly {@link otlp.KeyValueList.verify|verify} messages.
         * @function encode
         * @memberof otlp.KeyValueList
         * @static
         * @param {otlp.KeyValueList.$Properties} message KeyValueList message or plain object to encode
         * @param {$protobuf.Writer} [writer] Writer to encode to
         * @returns {$protobuf.Writer} Writer
         */
        KeyValueList.encode = function (message, writer, _depth) {
            if (!writer)
                writer = $Writer.create();
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            if (message.values != null && message.values.length)
                for (let i = 0; i < message.values.length; ++i)
                    $root.otlp.KeyValue.encode(message.values[i], writer.uint32(/* id 1, wireType 2 =*/10).fork(), _depth + 1).ldelim();
            if (message.$unknowns != null && $Object.hasOwnProperty.call(message, "$unknowns"))
                for (let i = 0; i < message.$unknowns.length; ++i)
                    writer.raw(message.$unknowns[i]);
            return writer;
        };

        /**
         * Decodes a KeyValueList message from the specified reader or buffer.
         * @function decode
         * @memberof otlp.KeyValueList
         * @static
         * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
         * @param {number} [length] Message length if known beforehand
         * @returns {otlp.KeyValueList & otlp.KeyValueList.$Shape} KeyValueList
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        KeyValueList.decode = function (reader, length, _end, _depth, _target) {
            if (!(reader instanceof $Reader))
                reader = $Reader.create(reader);
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $Reader.recursionLimit)
                throw $Error("max depth exceeded");
            let end, message;
            if (length === $undefined)
                end = reader.len;
            else {
                end = reader.pos + length;
                if (end > reader.len)
                    throw $RangeError("index out of range");
                length = reader.len;
                reader.len = end;
            }
            message = _target || new $root.otlp.KeyValueList();
            while (reader.pos < end) {
                let start = reader.pos;
                let tag = reader.tag();
                if (tag === _end) {
                    _end = $undefined;
                    break;
                }
                let wireType = tag & 7;
                switch (tag >>>= 3) {
                case 1: {
                        if (wireType !== 2)
                            break;
                        if (!(message.values && message.values.length))
                            message.values = [];
                        message.values.push($root.otlp.KeyValue.decode(reader, reader.size(), $undefined, _depth + 1));
                        continue;
                    }
                }
                reader.skipType(wireType, _depth, tag);
                if (!reader.discardUnknown) {
                    $util.makeProp(message, "$unknowns", false);
                    (message.$unknowns || (message.$unknowns = [])).push(reader.raw(start, reader.pos));
                }
            }
            if (length !== $undefined) {
                if (reader.pos !== end)
                    throw $RangeError("index out of range");
                reader.len = length;
            }
            if (_end !== $undefined)
                throw $Error("missing end group");
            return message;
        };

        /**
         * Creates a KeyValueList message from a plain object. Also converts values to their respective internal types.
         * @function fromObject
         * @memberof otlp.KeyValueList
         * @static
         * @param {Object.<string,*>} object Plain object
         * @returns {otlp.KeyValueList} KeyValueList
         */
        KeyValueList.fromObject = function (object, _depth) {
            if (object instanceof $root.otlp.KeyValueList)
                return object;
            if (!$util.isObject(object))
                throw $TypeError(".otlp.KeyValueList: object expected");
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let message = new $root.otlp.KeyValueList();
            if (object.values) {
                if (!$Array.isArray(object.values))
                    throw $TypeError(".otlp.KeyValueList.values: array expected");
                message.values = $Array(object.values.length);
                for (let i = 0; i < object.values.length; ++i) {
                    if (!$util.isObject(object.values[i]))
                        throw $TypeError(".otlp.KeyValueList.values: object expected");
                    message.values[i] = $root.otlp.KeyValue.fromObject(object.values[i], _depth + 1);
                }
            }
            return message;
        };

        /**
         * Creates a plain object from a KeyValueList message. Also converts values to other types if specified.
         * @function toObject
         * @memberof otlp.KeyValueList
         * @static
         * @param {otlp.KeyValueList} message KeyValueList
         * @param {$protobuf.IConversionOptions} [options] Conversion options
         * @returns {Object.<string,*>} Plain object
         */
        KeyValueList.toObject = function (message, options, _depth) {
            if (!options)
                options = {};
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let object = {};
            if (options.arrays || options.defaults)
                object.values = [];
            if (message.values && message.values.length) {
                object.values = $Array(message.values.length);
                for (let j = 0; j < message.values.length; ++j)
                    object.values[j] = $root.otlp.KeyValue.toObject(message.values[j], options, _depth + 1);
            }
            return object;
        };

        /**
         * Converts this KeyValueList to JSON.
         * @function toJSON
         * @memberof otlp.KeyValueList
         * @instance
         * @returns {Object.<string,*>} JSON object
         */
        KeyValueList.prototype.toJSON = function() {
            return KeyValueList.toObject(this, $protobuf.util.toJSONOptions);
        };

        /**
         * Gets the type url for KeyValueList
         * @function getTypeUrl
         * @memberof otlp.KeyValueList
         * @static
         * @param {string} [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns {string} The type url
         */
        KeyValueList.getTypeUrl = function(prefix) {
            if (prefix === $undefined)
                prefix = "type.googleapis.com";
            return prefix + "/otlp.KeyValueList";
        };

        return KeyValueList;
    })();

    otlp.KeyValue = (function() {

        /**
         * Properties of a KeyValue.
         * @typedef {Object} otlp.KeyValue.$Properties
         * @property {string|null} [key] KeyValue key
         * @property {otlp.AnyValue.$Properties|null} [value] KeyValue value
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */

        /**
         * Properties of a KeyValue.
         * @memberof otlp
         * @interface IKeyValue
         * @augments otlp.KeyValue.$Properties
         * @deprecated Use otlp.KeyValue.$Properties instead.
         */

        /**
         * Shape of a KeyValue.
         * @typedef {{
         *   key?: string|null;
         *   value?: otlp.AnyValue.$Shape|null;
         *   $unknowns?: Array.<Uint8Array>;
         * }} otlp.KeyValue.$Shape
         */

        /**
         * Constructs a new KeyValue.
         * @memberof otlp
         * @classdesc Represents a KeyValue.
         * @constructor
         * @param {otlp.KeyValue.$Properties=} [properties] Properties to set
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */
        const KeyValue = function (properties) {
            if (properties)
                for (let keys = $Object.keys(properties), i = 0; i < keys.length; ++i)
                    if (properties[keys[i]] != null && keys[i] !== "__proto__")
                        this[keys[i]] = properties[keys[i]];
        };

        /**
         * KeyValue key.
         * @member {string} key
         * @memberof otlp.KeyValue
         * @instance
         */
        KeyValue.prototype.key = "";

        /**
         * KeyValue value.
         * @member {otlp.AnyValue.$Properties|null|undefined} value
         * @memberof otlp.KeyValue
         * @instance
         */
        KeyValue.prototype.value = null;

        /**
         * Encodes the specified KeyValue message. Does not implicitly {@link otlp.KeyValue.verify|verify} messages.
         * @function encode
         * @memberof otlp.KeyValue
         * @static
         * @param {otlp.KeyValue.$Properties} message KeyValue message or plain object to encode
         * @param {$protobuf.Writer} [writer] Writer to encode to
         * @returns {$protobuf.Writer} Writer
         */
        KeyValue.encode = function (message, writer, _depth) {
            if (!writer)
                writer = $Writer.create();
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            if (message.key != null && $Object.hasOwnProperty.call(message, "key") && message.key !== "")
                writer.uint32(/* id 1, wireType 2 =*/10).string(message.key);
            if (message.value != null && $Object.hasOwnProperty.call(message, "value"))
                $root.otlp.AnyValue.encode(message.value, writer.uint32(/* id 2, wireType 2 =*/18).fork(), _depth + 1).ldelim();
            if (message.$unknowns != null && $Object.hasOwnProperty.call(message, "$unknowns"))
                for (let i = 0; i < message.$unknowns.length; ++i)
                    writer.raw(message.$unknowns[i]);
            return writer;
        };

        /**
         * Decodes a KeyValue message from the specified reader or buffer.
         * @function decode
         * @memberof otlp.KeyValue
         * @static
         * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
         * @param {number} [length] Message length if known beforehand
         * @returns {otlp.KeyValue & otlp.KeyValue.$Shape} KeyValue
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        KeyValue.decode = function (reader, length, _end, _depth, _target) {
            if (!(reader instanceof $Reader))
                reader = $Reader.create(reader);
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $Reader.recursionLimit)
                throw $Error("max depth exceeded");
            let end, message, value;
            if (length === $undefined)
                end = reader.len;
            else {
                end = reader.pos + length;
                if (end > reader.len)
                    throw $RangeError("index out of range");
                length = reader.len;
                reader.len = end;
            }
            message = _target || new $root.otlp.KeyValue();
            while (reader.pos < end) {
                let start = reader.pos;
                let tag = reader.tag();
                if (tag === _end) {
                    _end = $undefined;
                    break;
                }
                let wireType = tag & 7;
                switch (tag >>>= 3) {
                case 1: {
                        if (wireType !== 2)
                            break;
                        if ((value = reader.stringVerify()).length)
                            message.key = value;
                        else
                            delete message.key;
                        continue;
                    }
                case 2: {
                        if (wireType !== 2)
                            break;
                        message.value = $root.otlp.AnyValue.decode(reader, reader.size(), $undefined, _depth + 1, message.value);
                        continue;
                    }
                }
                reader.skipType(wireType, _depth, tag);
                if (!reader.discardUnknown) {
                    $util.makeProp(message, "$unknowns", false);
                    (message.$unknowns || (message.$unknowns = [])).push(reader.raw(start, reader.pos));
                }
            }
            if (length !== $undefined) {
                if (reader.pos !== end)
                    throw $RangeError("index out of range");
                reader.len = length;
            }
            if (_end !== $undefined)
                throw $Error("missing end group");
            return message;
        };

        /**
         * Creates a KeyValue message from a plain object. Also converts values to their respective internal types.
         * @function fromObject
         * @memberof otlp.KeyValue
         * @static
         * @param {Object.<string,*>} object Plain object
         * @returns {otlp.KeyValue} KeyValue
         */
        KeyValue.fromObject = function (object, _depth) {
            if (object instanceof $root.otlp.KeyValue)
                return object;
            if (!$util.isObject(object))
                throw $TypeError(".otlp.KeyValue: object expected");
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let message = new $root.otlp.KeyValue();
            if (object.key != null)
                if (typeof object.key !== "string" || object.key.length)
                    message.key = $String(object.key);
            if (object.value != null) {
                if (!$util.isObject(object.value))
                    throw $TypeError(".otlp.KeyValue.value: object expected");
                message.value = $root.otlp.AnyValue.fromObject(object.value, _depth + 1);
            }
            return message;
        };

        /**
         * Creates a plain object from a KeyValue message. Also converts values to other types if specified.
         * @function toObject
         * @memberof otlp.KeyValue
         * @static
         * @param {otlp.KeyValue} message KeyValue
         * @param {$protobuf.IConversionOptions} [options] Conversion options
         * @returns {Object.<string,*>} Plain object
         */
        KeyValue.toObject = function (message, options, _depth) {
            if (!options)
                options = {};
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let object = {};
            if (options.defaults) {
                object.key = "";
                object.value = null;
            }
            if (message.key != null && $Object.hasOwnProperty.call(message, "key"))
                object.key = message.key;
            if (message.value != null && $Object.hasOwnProperty.call(message, "value"))
                object.value = $root.otlp.AnyValue.toObject(message.value, options, _depth + 1);
            return object;
        };

        /**
         * Converts this KeyValue to JSON.
         * @function toJSON
         * @memberof otlp.KeyValue
         * @instance
         * @returns {Object.<string,*>} JSON object
         */
        KeyValue.prototype.toJSON = function() {
            return KeyValue.toObject(this, $protobuf.util.toJSONOptions);
        };

        /**
         * Gets the type url for KeyValue
         * @function getTypeUrl
         * @memberof otlp.KeyValue
         * @static
         * @param {string} [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns {string} The type url
         */
        KeyValue.getTypeUrl = function(prefix) {
            if (prefix === $undefined)
                prefix = "type.googleapis.com";
            return prefix + "/otlp.KeyValue";
        };

        return KeyValue;
    })();

    otlp.InstrumentationScope = (function() {

        /**
         * Properties of an InstrumentationScope.
         * @typedef {Object} otlp.InstrumentationScope.$Properties
         * @property {string|null} [name] InstrumentationScope name
         * @property {string|null} [version] InstrumentationScope version
         * @property {Array.<otlp.KeyValue.$Properties>|null} [attributes] InstrumentationScope attributes
         * @property {number|null} [droppedAttributesCount] InstrumentationScope droppedAttributesCount
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */

        /**
         * Properties of an InstrumentationScope.
         * @memberof otlp
         * @interface IInstrumentationScope
         * @augments otlp.InstrumentationScope.$Properties
         * @deprecated Use otlp.InstrumentationScope.$Properties instead.
         */

        /**
         * Shape of an InstrumentationScope.
         * @typedef {{
         *   name?: string|null;
         *   version?: string|null;
         *   attributes?: Array.<otlp.KeyValue.$Shape>|null;
         *   droppedAttributesCount?: number|null;
         *   $unknowns?: Array.<Uint8Array>;
         * }} otlp.InstrumentationScope.$Shape
         */

        /**
         * Constructs a new InstrumentationScope.
         * @memberof otlp
         * @classdesc Represents an InstrumentationScope.
         * @constructor
         * @param {otlp.InstrumentationScope.$Properties=} [properties] Properties to set
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */
        const InstrumentationScope = function (properties) {
            this.attributes = [];
            if (properties)
                for (let keys = $Object.keys(properties), i = 0; i < keys.length; ++i)
                    if (properties[keys[i]] != null && keys[i] !== "__proto__")
                        this[keys[i]] = properties[keys[i]];
        };

        /**
         * InstrumentationScope name.
         * @member {string} name
         * @memberof otlp.InstrumentationScope
         * @instance
         */
        InstrumentationScope.prototype.name = "";

        /**
         * InstrumentationScope version.
         * @member {string} version
         * @memberof otlp.InstrumentationScope
         * @instance
         */
        InstrumentationScope.prototype.version = "";

        /**
         * InstrumentationScope attributes.
         * @member {Array.<otlp.KeyValue.$Properties>} attributes
         * @memberof otlp.InstrumentationScope
         * @instance
         */
        InstrumentationScope.prototype.attributes = $util.emptyArray;

        /**
         * InstrumentationScope droppedAttributesCount.
         * @member {number} droppedAttributesCount
         * @memberof otlp.InstrumentationScope
         * @instance
         */
        InstrumentationScope.prototype.droppedAttributesCount = 0;

        /**
         * Encodes the specified InstrumentationScope message. Does not implicitly {@link otlp.InstrumentationScope.verify|verify} messages.
         * @function encode
         * @memberof otlp.InstrumentationScope
         * @static
         * @param {otlp.InstrumentationScope.$Properties} message InstrumentationScope message or plain object to encode
         * @param {$protobuf.Writer} [writer] Writer to encode to
         * @returns {$protobuf.Writer} Writer
         */
        InstrumentationScope.encode = function (message, writer, _depth) {
            if (!writer)
                writer = $Writer.create();
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            if (message.name != null && $Object.hasOwnProperty.call(message, "name") && message.name !== "")
                writer.uint32(/* id 1, wireType 2 =*/10).string(message.name);
            if (message.version != null && $Object.hasOwnProperty.call(message, "version") && message.version !== "")
                writer.uint32(/* id 2, wireType 2 =*/18).string(message.version);
            if (message.attributes != null && message.attributes.length)
                for (let i = 0; i < message.attributes.length; ++i)
                    $root.otlp.KeyValue.encode(message.attributes[i], writer.uint32(/* id 3, wireType 2 =*/26).fork(), _depth + 1).ldelim();
            if (message.droppedAttributesCount != null && $Object.hasOwnProperty.call(message, "droppedAttributesCount") && message.droppedAttributesCount !== 0)
                writer.uint32(/* id 4, wireType 0 =*/32).uint32(message.droppedAttributesCount);
            if (message.$unknowns != null && $Object.hasOwnProperty.call(message, "$unknowns"))
                for (let i = 0; i < message.$unknowns.length; ++i)
                    writer.raw(message.$unknowns[i]);
            return writer;
        };

        /**
         * Decodes an InstrumentationScope message from the specified reader or buffer.
         * @function decode
         * @memberof otlp.InstrumentationScope
         * @static
         * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
         * @param {number} [length] Message length if known beforehand
         * @returns {otlp.InstrumentationScope & otlp.InstrumentationScope.$Shape} InstrumentationScope
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        InstrumentationScope.decode = function (reader, length, _end, _depth, _target) {
            if (!(reader instanceof $Reader))
                reader = $Reader.create(reader);
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $Reader.recursionLimit)
                throw $Error("max depth exceeded");
            let end, message, value;
            if (length === $undefined)
                end = reader.len;
            else {
                end = reader.pos + length;
                if (end > reader.len)
                    throw $RangeError("index out of range");
                length = reader.len;
                reader.len = end;
            }
            message = _target || new $root.otlp.InstrumentationScope();
            while (reader.pos < end) {
                let start = reader.pos;
                let tag = reader.tag();
                if (tag === _end) {
                    _end = $undefined;
                    break;
                }
                let wireType = tag & 7;
                switch (tag >>>= 3) {
                case 1: {
                        if (wireType !== 2)
                            break;
                        if ((value = reader.stringVerify()).length)
                            message.name = value;
                        else
                            delete message.name;
                        continue;
                    }
                case 2: {
                        if (wireType !== 2)
                            break;
                        if ((value = reader.stringVerify()).length)
                            message.version = value;
                        else
                            delete message.version;
                        continue;
                    }
                case 3: {
                        if (wireType !== 2)
                            break;
                        if (!(message.attributes && message.attributes.length))
                            message.attributes = [];
                        message.attributes.push($root.otlp.KeyValue.decode(reader, reader.size(), $undefined, _depth + 1));
                        continue;
                    }
                case 4: {
                        if (wireType !== 0)
                            break;
                        if (value = reader.uint32())
                            message.droppedAttributesCount = value;
                        else
                            delete message.droppedAttributesCount;
                        continue;
                    }
                }
                reader.skipType(wireType, _depth, tag);
                if (!reader.discardUnknown) {
                    $util.makeProp(message, "$unknowns", false);
                    (message.$unknowns || (message.$unknowns = [])).push(reader.raw(start, reader.pos));
                }
            }
            if (length !== $undefined) {
                if (reader.pos !== end)
                    throw $RangeError("index out of range");
                reader.len = length;
            }
            if (_end !== $undefined)
                throw $Error("missing end group");
            return message;
        };

        /**
         * Creates an InstrumentationScope message from a plain object. Also converts values to their respective internal types.
         * @function fromObject
         * @memberof otlp.InstrumentationScope
         * @static
         * @param {Object.<string,*>} object Plain object
         * @returns {otlp.InstrumentationScope} InstrumentationScope
         */
        InstrumentationScope.fromObject = function (object, _depth) {
            if (object instanceof $root.otlp.InstrumentationScope)
                return object;
            if (!$util.isObject(object))
                throw $TypeError(".otlp.InstrumentationScope: object expected");
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let message = new $root.otlp.InstrumentationScope();
            if (object.name != null)
                if (typeof object.name !== "string" || object.name.length)
                    message.name = $String(object.name);
            if (object.version != null)
                if (typeof object.version !== "string" || object.version.length)
                    message.version = $String(object.version);
            if (object.attributes) {
                if (!$Array.isArray(object.attributes))
                    throw $TypeError(".otlp.InstrumentationScope.attributes: array expected");
                message.attributes = $Array(object.attributes.length);
                for (let i = 0; i < object.attributes.length; ++i) {
                    if (!$util.isObject(object.attributes[i]))
                        throw $TypeError(".otlp.InstrumentationScope.attributes: object expected");
                    message.attributes[i] = $root.otlp.KeyValue.fromObject(object.attributes[i], _depth + 1);
                }
            }
            if (object.droppedAttributesCount != null)
                if ($Number(object.droppedAttributesCount) !== 0)
                    message.droppedAttributesCount = object.droppedAttributesCount >>> 0;
            return message;
        };

        /**
         * Creates a plain object from an InstrumentationScope message. Also converts values to other types if specified.
         * @function toObject
         * @memberof otlp.InstrumentationScope
         * @static
         * @param {otlp.InstrumentationScope} message InstrumentationScope
         * @param {$protobuf.IConversionOptions} [options] Conversion options
         * @returns {Object.<string,*>} Plain object
         */
        InstrumentationScope.toObject = function (message, options, _depth) {
            if (!options)
                options = {};
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let object = {};
            if (options.arrays || options.defaults)
                object.attributes = [];
            if (options.defaults) {
                object.name = "";
                object.version = "";
                object.droppedAttributesCount = 0;
            }
            if (message.name != null && $Object.hasOwnProperty.call(message, "name"))
                object.name = message.name;
            if (message.version != null && $Object.hasOwnProperty.call(message, "version"))
                object.version = message.version;
            if (message.attributes && message.attributes.length) {
                object.attributes = $Array(message.attributes.length);
                for (let j = 0; j < message.attributes.length; ++j)
                    object.attributes[j] = $root.otlp.KeyValue.toObject(message.attributes[j], options, _depth + 1);
            }
            if (message.droppedAttributesCount != null && $Object.hasOwnProperty.call(message, "droppedAttributesCount"))
                object.droppedAttributesCount = message.droppedAttributesCount;
            return object;
        };

        /**
         * Converts this InstrumentationScope to JSON.
         * @function toJSON
         * @memberof otlp.InstrumentationScope
         * @instance
         * @returns {Object.<string,*>} JSON object
         */
        InstrumentationScope.prototype.toJSON = function() {
            return InstrumentationScope.toObject(this, $protobuf.util.toJSONOptions);
        };

        /**
         * Gets the type url for InstrumentationScope
         * @function getTypeUrl
         * @memberof otlp.InstrumentationScope
         * @static
         * @param {string} [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns {string} The type url
         */
        InstrumentationScope.getTypeUrl = function(prefix) {
            if (prefix === $undefined)
                prefix = "type.googleapis.com";
            return prefix + "/otlp.InstrumentationScope";
        };

        return InstrumentationScope;
    })();

    otlp.Resource = (function() {

        /**
         * Properties of a Resource.
         * @typedef {Object} otlp.Resource.$Properties
         * @property {Array.<otlp.KeyValue.$Properties>|null} [attributes] Resource attributes
         * @property {number|null} [droppedAttributesCount] Resource droppedAttributesCount
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */

        /**
         * Properties of a Resource.
         * @memberof otlp
         * @interface IResource
         * @augments otlp.Resource.$Properties
         * @deprecated Use otlp.Resource.$Properties instead.
         */

        /**
         * Shape of a Resource.
         * @typedef {{
         *   attributes?: Array.<otlp.KeyValue.$Shape>|null;
         *   droppedAttributesCount?: number|null;
         *   $unknowns?: Array.<Uint8Array>;
         * }} otlp.Resource.$Shape
         */

        /**
         * Constructs a new Resource.
         * @memberof otlp
         * @classdesc Represents a Resource.
         * @constructor
         * @param {otlp.Resource.$Properties=} [properties] Properties to set
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */
        const Resource = function (properties) {
            this.attributes = [];
            if (properties)
                for (let keys = $Object.keys(properties), i = 0; i < keys.length; ++i)
                    if (properties[keys[i]] != null && keys[i] !== "__proto__")
                        this[keys[i]] = properties[keys[i]];
        };

        /**
         * Resource attributes.
         * @member {Array.<otlp.KeyValue.$Properties>} attributes
         * @memberof otlp.Resource
         * @instance
         */
        Resource.prototype.attributes = $util.emptyArray;

        /**
         * Resource droppedAttributesCount.
         * @member {number} droppedAttributesCount
         * @memberof otlp.Resource
         * @instance
         */
        Resource.prototype.droppedAttributesCount = 0;

        /**
         * Encodes the specified Resource message. Does not implicitly {@link otlp.Resource.verify|verify} messages.
         * @function encode
         * @memberof otlp.Resource
         * @static
         * @param {otlp.Resource.$Properties} message Resource message or plain object to encode
         * @param {$protobuf.Writer} [writer] Writer to encode to
         * @returns {$protobuf.Writer} Writer
         */
        Resource.encode = function (message, writer, _depth) {
            if (!writer)
                writer = $Writer.create();
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            if (message.attributes != null && message.attributes.length)
                for (let i = 0; i < message.attributes.length; ++i)
                    $root.otlp.KeyValue.encode(message.attributes[i], writer.uint32(/* id 1, wireType 2 =*/10).fork(), _depth + 1).ldelim();
            if (message.droppedAttributesCount != null && $Object.hasOwnProperty.call(message, "droppedAttributesCount") && message.droppedAttributesCount !== 0)
                writer.uint32(/* id 2, wireType 0 =*/16).uint32(message.droppedAttributesCount);
            if (message.$unknowns != null && $Object.hasOwnProperty.call(message, "$unknowns"))
                for (let i = 0; i < message.$unknowns.length; ++i)
                    writer.raw(message.$unknowns[i]);
            return writer;
        };

        /**
         * Decodes a Resource message from the specified reader or buffer.
         * @function decode
         * @memberof otlp.Resource
         * @static
         * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
         * @param {number} [length] Message length if known beforehand
         * @returns {otlp.Resource & otlp.Resource.$Shape} Resource
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        Resource.decode = function (reader, length, _end, _depth, _target) {
            if (!(reader instanceof $Reader))
                reader = $Reader.create(reader);
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $Reader.recursionLimit)
                throw $Error("max depth exceeded");
            let end, message, value;
            if (length === $undefined)
                end = reader.len;
            else {
                end = reader.pos + length;
                if (end > reader.len)
                    throw $RangeError("index out of range");
                length = reader.len;
                reader.len = end;
            }
            message = _target || new $root.otlp.Resource();
            while (reader.pos < end) {
                let start = reader.pos;
                let tag = reader.tag();
                if (tag === _end) {
                    _end = $undefined;
                    break;
                }
                let wireType = tag & 7;
                switch (tag >>>= 3) {
                case 1: {
                        if (wireType !== 2)
                            break;
                        if (!(message.attributes && message.attributes.length))
                            message.attributes = [];
                        message.attributes.push($root.otlp.KeyValue.decode(reader, reader.size(), $undefined, _depth + 1));
                        continue;
                    }
                case 2: {
                        if (wireType !== 0)
                            break;
                        if (value = reader.uint32())
                            message.droppedAttributesCount = value;
                        else
                            delete message.droppedAttributesCount;
                        continue;
                    }
                }
                reader.skipType(wireType, _depth, tag);
                if (!reader.discardUnknown) {
                    $util.makeProp(message, "$unknowns", false);
                    (message.$unknowns || (message.$unknowns = [])).push(reader.raw(start, reader.pos));
                }
            }
            if (length !== $undefined) {
                if (reader.pos !== end)
                    throw $RangeError("index out of range");
                reader.len = length;
            }
            if (_end !== $undefined)
                throw $Error("missing end group");
            return message;
        };

        /**
         * Creates a Resource message from a plain object. Also converts values to their respective internal types.
         * @function fromObject
         * @memberof otlp.Resource
         * @static
         * @param {Object.<string,*>} object Plain object
         * @returns {otlp.Resource} Resource
         */
        Resource.fromObject = function (object, _depth) {
            if (object instanceof $root.otlp.Resource)
                return object;
            if (!$util.isObject(object))
                throw $TypeError(".otlp.Resource: object expected");
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let message = new $root.otlp.Resource();
            if (object.attributes) {
                if (!$Array.isArray(object.attributes))
                    throw $TypeError(".otlp.Resource.attributes: array expected");
                message.attributes = $Array(object.attributes.length);
                for (let i = 0; i < object.attributes.length; ++i) {
                    if (!$util.isObject(object.attributes[i]))
                        throw $TypeError(".otlp.Resource.attributes: object expected");
                    message.attributes[i] = $root.otlp.KeyValue.fromObject(object.attributes[i], _depth + 1);
                }
            }
            if (object.droppedAttributesCount != null)
                if ($Number(object.droppedAttributesCount) !== 0)
                    message.droppedAttributesCount = object.droppedAttributesCount >>> 0;
            return message;
        };

        /**
         * Creates a plain object from a Resource message. Also converts values to other types if specified.
         * @function toObject
         * @memberof otlp.Resource
         * @static
         * @param {otlp.Resource} message Resource
         * @param {$protobuf.IConversionOptions} [options] Conversion options
         * @returns {Object.<string,*>} Plain object
         */
        Resource.toObject = function (message, options, _depth) {
            if (!options)
                options = {};
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let object = {};
            if (options.arrays || options.defaults)
                object.attributes = [];
            if (options.defaults)
                object.droppedAttributesCount = 0;
            if (message.attributes && message.attributes.length) {
                object.attributes = $Array(message.attributes.length);
                for (let j = 0; j < message.attributes.length; ++j)
                    object.attributes[j] = $root.otlp.KeyValue.toObject(message.attributes[j], options, _depth + 1);
            }
            if (message.droppedAttributesCount != null && $Object.hasOwnProperty.call(message, "droppedAttributesCount"))
                object.droppedAttributesCount = message.droppedAttributesCount;
            return object;
        };

        /**
         * Converts this Resource to JSON.
         * @function toJSON
         * @memberof otlp.Resource
         * @instance
         * @returns {Object.<string,*>} JSON object
         */
        Resource.prototype.toJSON = function() {
            return Resource.toObject(this, $protobuf.util.toJSONOptions);
        };

        /**
         * Gets the type url for Resource
         * @function getTypeUrl
         * @memberof otlp.Resource
         * @static
         * @param {string} [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns {string} The type url
         */
        Resource.getTypeUrl = function(prefix) {
            if (prefix === $undefined)
                prefix = "type.googleapis.com";
            return prefix + "/otlp.Resource";
        };

        return Resource;
    })();

    otlp.ExportTraceServiceRequest = (function() {

        /**
         * Properties of an ExportTraceServiceRequest.
         * @typedef {Object} otlp.ExportTraceServiceRequest.$Properties
         * @property {Array.<otlp.ResourceSpans.$Properties>|null} [resourceSpans] ExportTraceServiceRequest resourceSpans
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */

        /**
         * Properties of an ExportTraceServiceRequest.
         * @memberof otlp
         * @interface IExportTraceServiceRequest
         * @augments otlp.ExportTraceServiceRequest.$Properties
         * @deprecated Use otlp.ExportTraceServiceRequest.$Properties instead.
         */

        /**
         * Shape of an ExportTraceServiceRequest.
         * @typedef {{
         *   resourceSpans?: Array.<otlp.ResourceSpans.$Shape>|null;
         *   $unknowns?: Array.<Uint8Array>;
         * }} otlp.ExportTraceServiceRequest.$Shape
         */

        /**
         * Constructs a new ExportTraceServiceRequest.
         * @memberof otlp
         * @classdesc Represents an ExportTraceServiceRequest.
         * @constructor
         * @param {otlp.ExportTraceServiceRequest.$Properties=} [properties] Properties to set
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */
        const ExportTraceServiceRequest = function (properties) {
            this.resourceSpans = [];
            if (properties)
                for (let keys = $Object.keys(properties), i = 0; i < keys.length; ++i)
                    if (properties[keys[i]] != null && keys[i] !== "__proto__")
                        this[keys[i]] = properties[keys[i]];
        };

        /**
         * ExportTraceServiceRequest resourceSpans.
         * @member {Array.<otlp.ResourceSpans.$Properties>} resourceSpans
         * @memberof otlp.ExportTraceServiceRequest
         * @instance
         */
        ExportTraceServiceRequest.prototype.resourceSpans = $util.emptyArray;

        /**
         * Encodes the specified ExportTraceServiceRequest message. Does not implicitly {@link otlp.ExportTraceServiceRequest.verify|verify} messages.
         * @function encode
         * @memberof otlp.ExportTraceServiceRequest
         * @static
         * @param {otlp.ExportTraceServiceRequest.$Properties} message ExportTraceServiceRequest message or plain object to encode
         * @param {$protobuf.Writer} [writer] Writer to encode to
         * @returns {$protobuf.Writer} Writer
         */
        ExportTraceServiceRequest.encode = function (message, writer, _depth) {
            if (!writer)
                writer = $Writer.create();
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            if (message.resourceSpans != null && message.resourceSpans.length)
                for (let i = 0; i < message.resourceSpans.length; ++i)
                    $root.otlp.ResourceSpans.encode(message.resourceSpans[i], writer.uint32(/* id 1, wireType 2 =*/10).fork(), _depth + 1).ldelim();
            if (message.$unknowns != null && $Object.hasOwnProperty.call(message, "$unknowns"))
                for (let i = 0; i < message.$unknowns.length; ++i)
                    writer.raw(message.$unknowns[i]);
            return writer;
        };

        /**
         * Decodes an ExportTraceServiceRequest message from the specified reader or buffer.
         * @function decode
         * @memberof otlp.ExportTraceServiceRequest
         * @static
         * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
         * @param {number} [length] Message length if known beforehand
         * @returns {otlp.ExportTraceServiceRequest & otlp.ExportTraceServiceRequest.$Shape} ExportTraceServiceRequest
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        ExportTraceServiceRequest.decode = function (reader, length, _end, _depth, _target) {
            if (!(reader instanceof $Reader))
                reader = $Reader.create(reader);
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $Reader.recursionLimit)
                throw $Error("max depth exceeded");
            let end, message;
            if (length === $undefined)
                end = reader.len;
            else {
                end = reader.pos + length;
                if (end > reader.len)
                    throw $RangeError("index out of range");
                length = reader.len;
                reader.len = end;
            }
            message = _target || new $root.otlp.ExportTraceServiceRequest();
            while (reader.pos < end) {
                let start = reader.pos;
                let tag = reader.tag();
                if (tag === _end) {
                    _end = $undefined;
                    break;
                }
                let wireType = tag & 7;
                switch (tag >>>= 3) {
                case 1: {
                        if (wireType !== 2)
                            break;
                        if (!(message.resourceSpans && message.resourceSpans.length))
                            message.resourceSpans = [];
                        message.resourceSpans.push($root.otlp.ResourceSpans.decode(reader, reader.size(), $undefined, _depth + 1));
                        continue;
                    }
                }
                reader.skipType(wireType, _depth, tag);
                if (!reader.discardUnknown) {
                    $util.makeProp(message, "$unknowns", false);
                    (message.$unknowns || (message.$unknowns = [])).push(reader.raw(start, reader.pos));
                }
            }
            if (length !== $undefined) {
                if (reader.pos !== end)
                    throw $RangeError("index out of range");
                reader.len = length;
            }
            if (_end !== $undefined)
                throw $Error("missing end group");
            return message;
        };

        /**
         * Creates an ExportTraceServiceRequest message from a plain object. Also converts values to their respective internal types.
         * @function fromObject
         * @memberof otlp.ExportTraceServiceRequest
         * @static
         * @param {Object.<string,*>} object Plain object
         * @returns {otlp.ExportTraceServiceRequest} ExportTraceServiceRequest
         */
        ExportTraceServiceRequest.fromObject = function (object, _depth) {
            if (object instanceof $root.otlp.ExportTraceServiceRequest)
                return object;
            if (!$util.isObject(object))
                throw $TypeError(".otlp.ExportTraceServiceRequest: object expected");
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let message = new $root.otlp.ExportTraceServiceRequest();
            if (object.resourceSpans) {
                if (!$Array.isArray(object.resourceSpans))
                    throw $TypeError(".otlp.ExportTraceServiceRequest.resourceSpans: array expected");
                message.resourceSpans = $Array(object.resourceSpans.length);
                for (let i = 0; i < object.resourceSpans.length; ++i) {
                    if (!$util.isObject(object.resourceSpans[i]))
                        throw $TypeError(".otlp.ExportTraceServiceRequest.resourceSpans: object expected");
                    message.resourceSpans[i] = $root.otlp.ResourceSpans.fromObject(object.resourceSpans[i], _depth + 1);
                }
            }
            return message;
        };

        /**
         * Creates a plain object from an ExportTraceServiceRequest message. Also converts values to other types if specified.
         * @function toObject
         * @memberof otlp.ExportTraceServiceRequest
         * @static
         * @param {otlp.ExportTraceServiceRequest} message ExportTraceServiceRequest
         * @param {$protobuf.IConversionOptions} [options] Conversion options
         * @returns {Object.<string,*>} Plain object
         */
        ExportTraceServiceRequest.toObject = function (message, options, _depth) {
            if (!options)
                options = {};
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let object = {};
            if (options.arrays || options.defaults)
                object.resourceSpans = [];
            if (message.resourceSpans && message.resourceSpans.length) {
                object.resourceSpans = $Array(message.resourceSpans.length);
                for (let j = 0; j < message.resourceSpans.length; ++j)
                    object.resourceSpans[j] = $root.otlp.ResourceSpans.toObject(message.resourceSpans[j], options, _depth + 1);
            }
            return object;
        };

        /**
         * Converts this ExportTraceServiceRequest to JSON.
         * @function toJSON
         * @memberof otlp.ExportTraceServiceRequest
         * @instance
         * @returns {Object.<string,*>} JSON object
         */
        ExportTraceServiceRequest.prototype.toJSON = function() {
            return ExportTraceServiceRequest.toObject(this, $protobuf.util.toJSONOptions);
        };

        /**
         * Gets the type url for ExportTraceServiceRequest
         * @function getTypeUrl
         * @memberof otlp.ExportTraceServiceRequest
         * @static
         * @param {string} [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns {string} The type url
         */
        ExportTraceServiceRequest.getTypeUrl = function(prefix) {
            if (prefix === $undefined)
                prefix = "type.googleapis.com";
            return prefix + "/otlp.ExportTraceServiceRequest";
        };

        return ExportTraceServiceRequest;
    })();

    otlp.ExportTraceServiceResponse = (function() {

        /**
         * Properties of an ExportTraceServiceResponse.
         * @typedef {Object} otlp.ExportTraceServiceResponse.$Properties
         * @property {otlp.ExportTracePartialSuccess.$Properties|null} [partialSuccess] ExportTraceServiceResponse partialSuccess
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */

        /**
         * Properties of an ExportTraceServiceResponse.
         * @memberof otlp
         * @interface IExportTraceServiceResponse
         * @augments otlp.ExportTraceServiceResponse.$Properties
         * @deprecated Use otlp.ExportTraceServiceResponse.$Properties instead.
         */

        /**
         * Shape of an ExportTraceServiceResponse.
         * @typedef {otlp.ExportTraceServiceResponse.$Properties} otlp.ExportTraceServiceResponse.$Shape
         */

        /**
         * Constructs a new ExportTraceServiceResponse.
         * @memberof otlp
         * @classdesc Represents an ExportTraceServiceResponse.
         * @constructor
         * @param {otlp.ExportTraceServiceResponse.$Properties=} [properties] Properties to set
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */
        const ExportTraceServiceResponse = function (properties) {
            if (properties)
                for (let keys = $Object.keys(properties), i = 0; i < keys.length; ++i)
                    if (properties[keys[i]] != null && keys[i] !== "__proto__")
                        this[keys[i]] = properties[keys[i]];
        };

        /**
         * ExportTraceServiceResponse partialSuccess.
         * @member {otlp.ExportTracePartialSuccess.$Properties|null|undefined} partialSuccess
         * @memberof otlp.ExportTraceServiceResponse
         * @instance
         */
        ExportTraceServiceResponse.prototype.partialSuccess = null;

        /**
         * Encodes the specified ExportTraceServiceResponse message. Does not implicitly {@link otlp.ExportTraceServiceResponse.verify|verify} messages.
         * @function encode
         * @memberof otlp.ExportTraceServiceResponse
         * @static
         * @param {otlp.ExportTraceServiceResponse.$Properties} message ExportTraceServiceResponse message or plain object to encode
         * @param {$protobuf.Writer} [writer] Writer to encode to
         * @returns {$protobuf.Writer} Writer
         */
        ExportTraceServiceResponse.encode = function (message, writer, _depth) {
            if (!writer)
                writer = $Writer.create();
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            if (message.partialSuccess != null && $Object.hasOwnProperty.call(message, "partialSuccess"))
                $root.otlp.ExportTracePartialSuccess.encode(message.partialSuccess, writer.uint32(/* id 1, wireType 2 =*/10).fork(), _depth + 1).ldelim();
            if (message.$unknowns != null && $Object.hasOwnProperty.call(message, "$unknowns"))
                for (let i = 0; i < message.$unknowns.length; ++i)
                    writer.raw(message.$unknowns[i]);
            return writer;
        };

        /**
         * Decodes an ExportTraceServiceResponse message from the specified reader or buffer.
         * @function decode
         * @memberof otlp.ExportTraceServiceResponse
         * @static
         * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
         * @param {number} [length] Message length if known beforehand
         * @returns {otlp.ExportTraceServiceResponse & otlp.ExportTraceServiceResponse.$Shape} ExportTraceServiceResponse
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        ExportTraceServiceResponse.decode = function (reader, length, _end, _depth, _target) {
            if (!(reader instanceof $Reader))
                reader = $Reader.create(reader);
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $Reader.recursionLimit)
                throw $Error("max depth exceeded");
            let end, message, value;
            if (length === $undefined)
                end = reader.len;
            else {
                end = reader.pos + length;
                if (end > reader.len)
                    throw $RangeError("index out of range");
                length = reader.len;
                reader.len = end;
            }
            message = _target || new $root.otlp.ExportTraceServiceResponse();
            while (reader.pos < end) {
                let start = reader.pos;
                let tag = reader.tag();
                if (tag === _end) {
                    _end = $undefined;
                    break;
                }
                let wireType = tag & 7;
                switch (tag >>>= 3) {
                case 1: {
                        if (wireType !== 2)
                            break;
                        message.partialSuccess = $root.otlp.ExportTracePartialSuccess.decode(reader, reader.size(), $undefined, _depth + 1, message.partialSuccess);
                        continue;
                    }
                }
                reader.skipType(wireType, _depth, tag);
                if (!reader.discardUnknown) {
                    $util.makeProp(message, "$unknowns", false);
                    (message.$unknowns || (message.$unknowns = [])).push(reader.raw(start, reader.pos));
                }
            }
            if (length !== $undefined) {
                if (reader.pos !== end)
                    throw $RangeError("index out of range");
                reader.len = length;
            }
            if (_end !== $undefined)
                throw $Error("missing end group");
            return message;
        };

        /**
         * Creates an ExportTraceServiceResponse message from a plain object. Also converts values to their respective internal types.
         * @function fromObject
         * @memberof otlp.ExportTraceServiceResponse
         * @static
         * @param {Object.<string,*>} object Plain object
         * @returns {otlp.ExportTraceServiceResponse} ExportTraceServiceResponse
         */
        ExportTraceServiceResponse.fromObject = function (object, _depth) {
            if (object instanceof $root.otlp.ExportTraceServiceResponse)
                return object;
            if (!$util.isObject(object))
                throw $TypeError(".otlp.ExportTraceServiceResponse: object expected");
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let message = new $root.otlp.ExportTraceServiceResponse();
            if (object.partialSuccess != null) {
                if (!$util.isObject(object.partialSuccess))
                    throw $TypeError(".otlp.ExportTraceServiceResponse.partialSuccess: object expected");
                message.partialSuccess = $root.otlp.ExportTracePartialSuccess.fromObject(object.partialSuccess, _depth + 1);
            }
            return message;
        };

        /**
         * Creates a plain object from an ExportTraceServiceResponse message. Also converts values to other types if specified.
         * @function toObject
         * @memberof otlp.ExportTraceServiceResponse
         * @static
         * @param {otlp.ExportTraceServiceResponse} message ExportTraceServiceResponse
         * @param {$protobuf.IConversionOptions} [options] Conversion options
         * @returns {Object.<string,*>} Plain object
         */
        ExportTraceServiceResponse.toObject = function (message, options, _depth) {
            if (!options)
                options = {};
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let object = {};
            if (options.defaults)
                object.partialSuccess = null;
            if (message.partialSuccess != null && $Object.hasOwnProperty.call(message, "partialSuccess"))
                object.partialSuccess = $root.otlp.ExportTracePartialSuccess.toObject(message.partialSuccess, options, _depth + 1);
            return object;
        };

        /**
         * Converts this ExportTraceServiceResponse to JSON.
         * @function toJSON
         * @memberof otlp.ExportTraceServiceResponse
         * @instance
         * @returns {Object.<string,*>} JSON object
         */
        ExportTraceServiceResponse.prototype.toJSON = function() {
            return ExportTraceServiceResponse.toObject(this, $protobuf.util.toJSONOptions);
        };

        /**
         * Gets the type url for ExportTraceServiceResponse
         * @function getTypeUrl
         * @memberof otlp.ExportTraceServiceResponse
         * @static
         * @param {string} [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns {string} The type url
         */
        ExportTraceServiceResponse.getTypeUrl = function(prefix) {
            if (prefix === $undefined)
                prefix = "type.googleapis.com";
            return prefix + "/otlp.ExportTraceServiceResponse";
        };

        return ExportTraceServiceResponse;
    })();

    otlp.ExportTracePartialSuccess = (function() {

        /**
         * Properties of an ExportTracePartialSuccess.
         * @typedef {Object} otlp.ExportTracePartialSuccess.$Properties
         * @property {number|Long|null} [rejectedSpans] ExportTracePartialSuccess rejectedSpans
         * @property {string|null} [errorMessage] ExportTracePartialSuccess errorMessage
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */

        /**
         * Properties of an ExportTracePartialSuccess.
         * @memberof otlp
         * @interface IExportTracePartialSuccess
         * @augments otlp.ExportTracePartialSuccess.$Properties
         * @deprecated Use otlp.ExportTracePartialSuccess.$Properties instead.
         */

        /**
         * Shape of an ExportTracePartialSuccess.
         * @typedef {otlp.ExportTracePartialSuccess.$Properties} otlp.ExportTracePartialSuccess.$Shape
         */

        /**
         * Constructs a new ExportTracePartialSuccess.
         * @memberof otlp
         * @classdesc Represents an ExportTracePartialSuccess.
         * @constructor
         * @param {otlp.ExportTracePartialSuccess.$Properties=} [properties] Properties to set
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */
        const ExportTracePartialSuccess = function (properties) {
            if (properties)
                for (let keys = $Object.keys(properties), i = 0; i < keys.length; ++i)
                    if (properties[keys[i]] != null && keys[i] !== "__proto__")
                        this[keys[i]] = properties[keys[i]];
        };

        /**
         * ExportTracePartialSuccess rejectedSpans.
         * @member {number|Long} rejectedSpans
         * @memberof otlp.ExportTracePartialSuccess
         * @instance
         */
        ExportTracePartialSuccess.prototype.rejectedSpans = $util.Long ? $util.Long.fromBits(0,0,false) : 0;

        /**
         * ExportTracePartialSuccess errorMessage.
         * @member {string} errorMessage
         * @memberof otlp.ExportTracePartialSuccess
         * @instance
         */
        ExportTracePartialSuccess.prototype.errorMessage = "";

        /**
         * Encodes the specified ExportTracePartialSuccess message. Does not implicitly {@link otlp.ExportTracePartialSuccess.verify|verify} messages.
         * @function encode
         * @memberof otlp.ExportTracePartialSuccess
         * @static
         * @param {otlp.ExportTracePartialSuccess.$Properties} message ExportTracePartialSuccess message or plain object to encode
         * @param {$protobuf.Writer} [writer] Writer to encode to
         * @returns {$protobuf.Writer} Writer
         */
        ExportTracePartialSuccess.encode = function (message, writer, _depth) {
            if (!writer)
                writer = $Writer.create();
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            if (message.rejectedSpans != null && $Object.hasOwnProperty.call(message, "rejectedSpans") && (typeof message.rejectedSpans === "object" ? message.rejectedSpans.low || message.rejectedSpans.high : message.rejectedSpans !== 0))
                writer.uint32(/* id 1, wireType 0 =*/8).int64(message.rejectedSpans);
            if (message.errorMessage != null && $Object.hasOwnProperty.call(message, "errorMessage") && message.errorMessage !== "")
                writer.uint32(/* id 2, wireType 2 =*/18).string(message.errorMessage);
            if (message.$unknowns != null && $Object.hasOwnProperty.call(message, "$unknowns"))
                for (let i = 0; i < message.$unknowns.length; ++i)
                    writer.raw(message.$unknowns[i]);
            return writer;
        };

        /**
         * Decodes an ExportTracePartialSuccess message from the specified reader or buffer.
         * @function decode
         * @memberof otlp.ExportTracePartialSuccess
         * @static
         * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
         * @param {number} [length] Message length if known beforehand
         * @returns {otlp.ExportTracePartialSuccess & otlp.ExportTracePartialSuccess.$Shape} ExportTracePartialSuccess
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        ExportTracePartialSuccess.decode = function (reader, length, _end, _depth, _target) {
            if (!(reader instanceof $Reader))
                reader = $Reader.create(reader);
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $Reader.recursionLimit)
                throw $Error("max depth exceeded");
            let end, message, value;
            if (length === $undefined)
                end = reader.len;
            else {
                end = reader.pos + length;
                if (end > reader.len)
                    throw $RangeError("index out of range");
                length = reader.len;
                reader.len = end;
            }
            message = _target || new $root.otlp.ExportTracePartialSuccess();
            while (reader.pos < end) {
                let start = reader.pos;
                let tag = reader.tag();
                if (tag === _end) {
                    _end = $undefined;
                    break;
                }
                let wireType = tag & 7;
                switch (tag >>>= 3) {
                case 1: {
                        if (wireType !== 0)
                            break;
                        if (typeof (value = reader.int64()) === "object" ? value.low || value.high : value !== 0)
                            message.rejectedSpans = value;
                        else
                            delete message.rejectedSpans;
                        continue;
                    }
                case 2: {
                        if (wireType !== 2)
                            break;
                        if ((value = reader.stringVerify()).length)
                            message.errorMessage = value;
                        else
                            delete message.errorMessage;
                        continue;
                    }
                }
                reader.skipType(wireType, _depth, tag);
                if (!reader.discardUnknown) {
                    $util.makeProp(message, "$unknowns", false);
                    (message.$unknowns || (message.$unknowns = [])).push(reader.raw(start, reader.pos));
                }
            }
            if (length !== $undefined) {
                if (reader.pos !== end)
                    throw $RangeError("index out of range");
                reader.len = length;
            }
            if (_end !== $undefined)
                throw $Error("missing end group");
            return message;
        };

        /**
         * Creates an ExportTracePartialSuccess message from a plain object. Also converts values to their respective internal types.
         * @function fromObject
         * @memberof otlp.ExportTracePartialSuccess
         * @static
         * @param {Object.<string,*>} object Plain object
         * @returns {otlp.ExportTracePartialSuccess} ExportTracePartialSuccess
         */
        ExportTracePartialSuccess.fromObject = function (object, _depth) {
            if (object instanceof $root.otlp.ExportTracePartialSuccess)
                return object;
            if (!$util.isObject(object))
                throw $TypeError(".otlp.ExportTracePartialSuccess: object expected");
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let message = new $root.otlp.ExportTracePartialSuccess();
            if (object.rejectedSpans != null)
                if (typeof object.rejectedSpans === "object" ? object.rejectedSpans.low || object.rejectedSpans.high : $Number(object.rejectedSpans) !== 0)
                    if ($util.Long)
                        message.rejectedSpans = $util.Long.fromValue(object.rejectedSpans, false);
                    else if (typeof object.rejectedSpans === "string")
                        message.rejectedSpans = $parseInt(object.rejectedSpans, 10);
                    else if (typeof object.rejectedSpans === "number")
                        message.rejectedSpans = object.rejectedSpans;
                    else if (typeof object.rejectedSpans === "object")
                        message.rejectedSpans = new $util.LongBits(object.rejectedSpans.low >>> 0, object.rejectedSpans.high >>> 0).toNumber();
            if (object.errorMessage != null)
                if (typeof object.errorMessage !== "string" || object.errorMessage.length)
                    message.errorMessage = $String(object.errorMessage);
            return message;
        };

        /**
         * Creates a plain object from an ExportTracePartialSuccess message. Also converts values to other types if specified.
         * @function toObject
         * @memberof otlp.ExportTracePartialSuccess
         * @static
         * @param {otlp.ExportTracePartialSuccess} message ExportTracePartialSuccess
         * @param {$protobuf.IConversionOptions} [options] Conversion options
         * @returns {Object.<string,*>} Plain object
         */
        ExportTracePartialSuccess.toObject = function (message, options, _depth) {
            if (!options)
                options = {};
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let object = {};
            if (options.defaults) {
                if ($util.Long) {
                    let long = new $util.Long(0, 0, false);
                    object.rejectedSpans = options.longs === $String ? long.toString() : options.longs === $Number ? long.toNumber() : typeof $BigInt !== "undefined" && options.longs === $BigInt ? long.toBigInt() : long;
                } else
                    object.rejectedSpans = options.longs === $String ? "0" : typeof $BigInt !== "undefined" && options.longs === $BigInt ? $BigInt("0") : 0;
                object.errorMessage = "";
            }
            if (message.rejectedSpans != null && $Object.hasOwnProperty.call(message, "rejectedSpans"))
                if (typeof $BigInt !== "undefined" && options.longs === $BigInt)
                    object.rejectedSpans = typeof message.rejectedSpans === "number" ? $BigInt(message.rejectedSpans) : $util.Long.fromBits(message.rejectedSpans.low >>> 0, message.rejectedSpans.high >>> 0, false).toBigInt();
                else if (typeof message.rejectedSpans === "number")
                    object.rejectedSpans = options.longs === $String ? $String(message.rejectedSpans) : message.rejectedSpans;
                else
                    object.rejectedSpans = options.longs === $String ? $util.Long.prototype.toString.call(message.rejectedSpans) : options.longs === $Number ? new $util.LongBits(message.rejectedSpans.low >>> 0, message.rejectedSpans.high >>> 0).toNumber() : message.rejectedSpans;
            if (message.errorMessage != null && $Object.hasOwnProperty.call(message, "errorMessage"))
                object.errorMessage = message.errorMessage;
            return object;
        };

        /**
         * Converts this ExportTracePartialSuccess to JSON.
         * @function toJSON
         * @memberof otlp.ExportTracePartialSuccess
         * @instance
         * @returns {Object.<string,*>} JSON object
         */
        ExportTracePartialSuccess.prototype.toJSON = function() {
            return ExportTracePartialSuccess.toObject(this, $protobuf.util.toJSONOptions);
        };

        /**
         * Gets the type url for ExportTracePartialSuccess
         * @function getTypeUrl
         * @memberof otlp.ExportTracePartialSuccess
         * @static
         * @param {string} [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns {string} The type url
         */
        ExportTracePartialSuccess.getTypeUrl = function(prefix) {
            if (prefix === $undefined)
                prefix = "type.googleapis.com";
            return prefix + "/otlp.ExportTracePartialSuccess";
        };

        return ExportTracePartialSuccess;
    })();

    otlp.ResourceSpans = (function() {

        /**
         * Properties of a ResourceSpans.
         * @typedef {Object} otlp.ResourceSpans.$Properties
         * @property {otlp.Resource.$Properties|null} [resource] ResourceSpans resource
         * @property {Array.<otlp.ScopeSpans.$Properties>|null} [scopeSpans] ResourceSpans scopeSpans
         * @property {string|null} [schemaUrl] ResourceSpans schemaUrl
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */

        /**
         * Properties of a ResourceSpans.
         * @memberof otlp
         * @interface IResourceSpans
         * @augments otlp.ResourceSpans.$Properties
         * @deprecated Use otlp.ResourceSpans.$Properties instead.
         */

        /**
         * Shape of a ResourceSpans.
         * @typedef {{
         *   resource?: otlp.Resource.$Shape|null;
         *   scopeSpans?: Array.<otlp.ScopeSpans.$Shape>|null;
         *   schemaUrl?: string|null;
         *   $unknowns?: Array.<Uint8Array>;
         * }} otlp.ResourceSpans.$Shape
         */

        /**
         * Constructs a new ResourceSpans.
         * @memberof otlp
         * @classdesc Represents a ResourceSpans.
         * @constructor
         * @param {otlp.ResourceSpans.$Properties=} [properties] Properties to set
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */
        const ResourceSpans = function (properties) {
            this.scopeSpans = [];
            if (properties)
                for (let keys = $Object.keys(properties), i = 0; i < keys.length; ++i)
                    if (properties[keys[i]] != null && keys[i] !== "__proto__")
                        this[keys[i]] = properties[keys[i]];
        };

        /**
         * ResourceSpans resource.
         * @member {otlp.Resource.$Properties|null|undefined} resource
         * @memberof otlp.ResourceSpans
         * @instance
         */
        ResourceSpans.prototype.resource = null;

        /**
         * ResourceSpans scopeSpans.
         * @member {Array.<otlp.ScopeSpans.$Properties>} scopeSpans
         * @memberof otlp.ResourceSpans
         * @instance
         */
        ResourceSpans.prototype.scopeSpans = $util.emptyArray;

        /**
         * ResourceSpans schemaUrl.
         * @member {string} schemaUrl
         * @memberof otlp.ResourceSpans
         * @instance
         */
        ResourceSpans.prototype.schemaUrl = "";

        /**
         * Encodes the specified ResourceSpans message. Does not implicitly {@link otlp.ResourceSpans.verify|verify} messages.
         * @function encode
         * @memberof otlp.ResourceSpans
         * @static
         * @param {otlp.ResourceSpans.$Properties} message ResourceSpans message or plain object to encode
         * @param {$protobuf.Writer} [writer] Writer to encode to
         * @returns {$protobuf.Writer} Writer
         */
        ResourceSpans.encode = function (message, writer, _depth) {
            if (!writer)
                writer = $Writer.create();
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            if (message.resource != null && $Object.hasOwnProperty.call(message, "resource"))
                $root.otlp.Resource.encode(message.resource, writer.uint32(/* id 1, wireType 2 =*/10).fork(), _depth + 1).ldelim();
            if (message.scopeSpans != null && message.scopeSpans.length)
                for (let i = 0; i < message.scopeSpans.length; ++i)
                    $root.otlp.ScopeSpans.encode(message.scopeSpans[i], writer.uint32(/* id 2, wireType 2 =*/18).fork(), _depth + 1).ldelim();
            if (message.schemaUrl != null && $Object.hasOwnProperty.call(message, "schemaUrl") && message.schemaUrl !== "")
                writer.uint32(/* id 3, wireType 2 =*/26).string(message.schemaUrl);
            if (message.$unknowns != null && $Object.hasOwnProperty.call(message, "$unknowns"))
                for (let i = 0; i < message.$unknowns.length; ++i)
                    writer.raw(message.$unknowns[i]);
            return writer;
        };

        /**
         * Decodes a ResourceSpans message from the specified reader or buffer.
         * @function decode
         * @memberof otlp.ResourceSpans
         * @static
         * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
         * @param {number} [length] Message length if known beforehand
         * @returns {otlp.ResourceSpans & otlp.ResourceSpans.$Shape} ResourceSpans
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        ResourceSpans.decode = function (reader, length, _end, _depth, _target) {
            if (!(reader instanceof $Reader))
                reader = $Reader.create(reader);
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $Reader.recursionLimit)
                throw $Error("max depth exceeded");
            let end, message, value;
            if (length === $undefined)
                end = reader.len;
            else {
                end = reader.pos + length;
                if (end > reader.len)
                    throw $RangeError("index out of range");
                length = reader.len;
                reader.len = end;
            }
            message = _target || new $root.otlp.ResourceSpans();
            while (reader.pos < end) {
                let start = reader.pos;
                let tag = reader.tag();
                if (tag === _end) {
                    _end = $undefined;
                    break;
                }
                let wireType = tag & 7;
                switch (tag >>>= 3) {
                case 1: {
                        if (wireType !== 2)
                            break;
                        message.resource = $root.otlp.Resource.decode(reader, reader.size(), $undefined, _depth + 1, message.resource);
                        continue;
                    }
                case 2: {
                        if (wireType !== 2)
                            break;
                        if (!(message.scopeSpans && message.scopeSpans.length))
                            message.scopeSpans = [];
                        message.scopeSpans.push($root.otlp.ScopeSpans.decode(reader, reader.size(), $undefined, _depth + 1));
                        continue;
                    }
                case 3: {
                        if (wireType !== 2)
                            break;
                        if ((value = reader.stringVerify()).length)
                            message.schemaUrl = value;
                        else
                            delete message.schemaUrl;
                        continue;
                    }
                }
                reader.skipType(wireType, _depth, tag);
                if (!reader.discardUnknown) {
                    $util.makeProp(message, "$unknowns", false);
                    (message.$unknowns || (message.$unknowns = [])).push(reader.raw(start, reader.pos));
                }
            }
            if (length !== $undefined) {
                if (reader.pos !== end)
                    throw $RangeError("index out of range");
                reader.len = length;
            }
            if (_end !== $undefined)
                throw $Error("missing end group");
            return message;
        };

        /**
         * Creates a ResourceSpans message from a plain object. Also converts values to their respective internal types.
         * @function fromObject
         * @memberof otlp.ResourceSpans
         * @static
         * @param {Object.<string,*>} object Plain object
         * @returns {otlp.ResourceSpans} ResourceSpans
         */
        ResourceSpans.fromObject = function (object, _depth) {
            if (object instanceof $root.otlp.ResourceSpans)
                return object;
            if (!$util.isObject(object))
                throw $TypeError(".otlp.ResourceSpans: object expected");
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let message = new $root.otlp.ResourceSpans();
            if (object.resource != null) {
                if (!$util.isObject(object.resource))
                    throw $TypeError(".otlp.ResourceSpans.resource: object expected");
                message.resource = $root.otlp.Resource.fromObject(object.resource, _depth + 1);
            }
            if (object.scopeSpans) {
                if (!$Array.isArray(object.scopeSpans))
                    throw $TypeError(".otlp.ResourceSpans.scopeSpans: array expected");
                message.scopeSpans = $Array(object.scopeSpans.length);
                for (let i = 0; i < object.scopeSpans.length; ++i) {
                    if (!$util.isObject(object.scopeSpans[i]))
                        throw $TypeError(".otlp.ResourceSpans.scopeSpans: object expected");
                    message.scopeSpans[i] = $root.otlp.ScopeSpans.fromObject(object.scopeSpans[i], _depth + 1);
                }
            }
            if (object.schemaUrl != null)
                if (typeof object.schemaUrl !== "string" || object.schemaUrl.length)
                    message.schemaUrl = $String(object.schemaUrl);
            return message;
        };

        /**
         * Creates a plain object from a ResourceSpans message. Also converts values to other types if specified.
         * @function toObject
         * @memberof otlp.ResourceSpans
         * @static
         * @param {otlp.ResourceSpans} message ResourceSpans
         * @param {$protobuf.IConversionOptions} [options] Conversion options
         * @returns {Object.<string,*>} Plain object
         */
        ResourceSpans.toObject = function (message, options, _depth) {
            if (!options)
                options = {};
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let object = {};
            if (options.arrays || options.defaults)
                object.scopeSpans = [];
            if (options.defaults) {
                object.resource = null;
                object.schemaUrl = "";
            }
            if (message.resource != null && $Object.hasOwnProperty.call(message, "resource"))
                object.resource = $root.otlp.Resource.toObject(message.resource, options, _depth + 1);
            if (message.scopeSpans && message.scopeSpans.length) {
                object.scopeSpans = $Array(message.scopeSpans.length);
                for (let j = 0; j < message.scopeSpans.length; ++j)
                    object.scopeSpans[j] = $root.otlp.ScopeSpans.toObject(message.scopeSpans[j], options, _depth + 1);
            }
            if (message.schemaUrl != null && $Object.hasOwnProperty.call(message, "schemaUrl"))
                object.schemaUrl = message.schemaUrl;
            return object;
        };

        /**
         * Converts this ResourceSpans to JSON.
         * @function toJSON
         * @memberof otlp.ResourceSpans
         * @instance
         * @returns {Object.<string,*>} JSON object
         */
        ResourceSpans.prototype.toJSON = function() {
            return ResourceSpans.toObject(this, $protobuf.util.toJSONOptions);
        };

        /**
         * Gets the type url for ResourceSpans
         * @function getTypeUrl
         * @memberof otlp.ResourceSpans
         * @static
         * @param {string} [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns {string} The type url
         */
        ResourceSpans.getTypeUrl = function(prefix) {
            if (prefix === $undefined)
                prefix = "type.googleapis.com";
            return prefix + "/otlp.ResourceSpans";
        };

        return ResourceSpans;
    })();

    otlp.ScopeSpans = (function() {

        /**
         * Properties of a ScopeSpans.
         * @typedef {Object} otlp.ScopeSpans.$Properties
         * @property {otlp.InstrumentationScope.$Properties|null} [scope] ScopeSpans scope
         * @property {Array.<otlp.Span.$Properties>|null} [spans] ScopeSpans spans
         * @property {string|null} [schemaUrl] ScopeSpans schemaUrl
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */

        /**
         * Properties of a ScopeSpans.
         * @memberof otlp
         * @interface IScopeSpans
         * @augments otlp.ScopeSpans.$Properties
         * @deprecated Use otlp.ScopeSpans.$Properties instead.
         */

        /**
         * Shape of a ScopeSpans.
         * @typedef {{
         *   scope?: otlp.InstrumentationScope.$Shape|null;
         *   spans?: Array.<otlp.Span.$Shape>|null;
         *   schemaUrl?: string|null;
         *   $unknowns?: Array.<Uint8Array>;
         * }} otlp.ScopeSpans.$Shape
         */

        /**
         * Constructs a new ScopeSpans.
         * @memberof otlp
         * @classdesc Represents a ScopeSpans.
         * @constructor
         * @param {otlp.ScopeSpans.$Properties=} [properties] Properties to set
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */
        const ScopeSpans = function (properties) {
            this.spans = [];
            if (properties)
                for (let keys = $Object.keys(properties), i = 0; i < keys.length; ++i)
                    if (properties[keys[i]] != null && keys[i] !== "__proto__")
                        this[keys[i]] = properties[keys[i]];
        };

        /**
         * ScopeSpans scope.
         * @member {otlp.InstrumentationScope.$Properties|null|undefined} scope
         * @memberof otlp.ScopeSpans
         * @instance
         */
        ScopeSpans.prototype.scope = null;

        /**
         * ScopeSpans spans.
         * @member {Array.<otlp.Span.$Properties>} spans
         * @memberof otlp.ScopeSpans
         * @instance
         */
        ScopeSpans.prototype.spans = $util.emptyArray;

        /**
         * ScopeSpans schemaUrl.
         * @member {string} schemaUrl
         * @memberof otlp.ScopeSpans
         * @instance
         */
        ScopeSpans.prototype.schemaUrl = "";

        /**
         * Encodes the specified ScopeSpans message. Does not implicitly {@link otlp.ScopeSpans.verify|verify} messages.
         * @function encode
         * @memberof otlp.ScopeSpans
         * @static
         * @param {otlp.ScopeSpans.$Properties} message ScopeSpans message or plain object to encode
         * @param {$protobuf.Writer} [writer] Writer to encode to
         * @returns {$protobuf.Writer} Writer
         */
        ScopeSpans.encode = function (message, writer, _depth) {
            if (!writer)
                writer = $Writer.create();
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            if (message.scope != null && $Object.hasOwnProperty.call(message, "scope"))
                $root.otlp.InstrumentationScope.encode(message.scope, writer.uint32(/* id 1, wireType 2 =*/10).fork(), _depth + 1).ldelim();
            if (message.spans != null && message.spans.length)
                for (let i = 0; i < message.spans.length; ++i)
                    $root.otlp.Span.encode(message.spans[i], writer.uint32(/* id 2, wireType 2 =*/18).fork(), _depth + 1).ldelim();
            if (message.schemaUrl != null && $Object.hasOwnProperty.call(message, "schemaUrl") && message.schemaUrl !== "")
                writer.uint32(/* id 3, wireType 2 =*/26).string(message.schemaUrl);
            if (message.$unknowns != null && $Object.hasOwnProperty.call(message, "$unknowns"))
                for (let i = 0; i < message.$unknowns.length; ++i)
                    writer.raw(message.$unknowns[i]);
            return writer;
        };

        /**
         * Decodes a ScopeSpans message from the specified reader or buffer.
         * @function decode
         * @memberof otlp.ScopeSpans
         * @static
         * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
         * @param {number} [length] Message length if known beforehand
         * @returns {otlp.ScopeSpans & otlp.ScopeSpans.$Shape} ScopeSpans
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        ScopeSpans.decode = function (reader, length, _end, _depth, _target) {
            if (!(reader instanceof $Reader))
                reader = $Reader.create(reader);
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $Reader.recursionLimit)
                throw $Error("max depth exceeded");
            let end, message, value;
            if (length === $undefined)
                end = reader.len;
            else {
                end = reader.pos + length;
                if (end > reader.len)
                    throw $RangeError("index out of range");
                length = reader.len;
                reader.len = end;
            }
            message = _target || new $root.otlp.ScopeSpans();
            while (reader.pos < end) {
                let start = reader.pos;
                let tag = reader.tag();
                if (tag === _end) {
                    _end = $undefined;
                    break;
                }
                let wireType = tag & 7;
                switch (tag >>>= 3) {
                case 1: {
                        if (wireType !== 2)
                            break;
                        message.scope = $root.otlp.InstrumentationScope.decode(reader, reader.size(), $undefined, _depth + 1, message.scope);
                        continue;
                    }
                case 2: {
                        if (wireType !== 2)
                            break;
                        if (!(message.spans && message.spans.length))
                            message.spans = [];
                        message.spans.push($root.otlp.Span.decode(reader, reader.size(), $undefined, _depth + 1));
                        continue;
                    }
                case 3: {
                        if (wireType !== 2)
                            break;
                        if ((value = reader.stringVerify()).length)
                            message.schemaUrl = value;
                        else
                            delete message.schemaUrl;
                        continue;
                    }
                }
                reader.skipType(wireType, _depth, tag);
                if (!reader.discardUnknown) {
                    $util.makeProp(message, "$unknowns", false);
                    (message.$unknowns || (message.$unknowns = [])).push(reader.raw(start, reader.pos));
                }
            }
            if (length !== $undefined) {
                if (reader.pos !== end)
                    throw $RangeError("index out of range");
                reader.len = length;
            }
            if (_end !== $undefined)
                throw $Error("missing end group");
            return message;
        };

        /**
         * Creates a ScopeSpans message from a plain object. Also converts values to their respective internal types.
         * @function fromObject
         * @memberof otlp.ScopeSpans
         * @static
         * @param {Object.<string,*>} object Plain object
         * @returns {otlp.ScopeSpans} ScopeSpans
         */
        ScopeSpans.fromObject = function (object, _depth) {
            if (object instanceof $root.otlp.ScopeSpans)
                return object;
            if (!$util.isObject(object))
                throw $TypeError(".otlp.ScopeSpans: object expected");
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let message = new $root.otlp.ScopeSpans();
            if (object.scope != null) {
                if (!$util.isObject(object.scope))
                    throw $TypeError(".otlp.ScopeSpans.scope: object expected");
                message.scope = $root.otlp.InstrumentationScope.fromObject(object.scope, _depth + 1);
            }
            if (object.spans) {
                if (!$Array.isArray(object.spans))
                    throw $TypeError(".otlp.ScopeSpans.spans: array expected");
                message.spans = $Array(object.spans.length);
                for (let i = 0; i < object.spans.length; ++i) {
                    if (!$util.isObject(object.spans[i]))
                        throw $TypeError(".otlp.ScopeSpans.spans: object expected");
                    message.spans[i] = $root.otlp.Span.fromObject(object.spans[i], _depth + 1);
                }
            }
            if (object.schemaUrl != null)
                if (typeof object.schemaUrl !== "string" || object.schemaUrl.length)
                    message.schemaUrl = $String(object.schemaUrl);
            return message;
        };

        /**
         * Creates a plain object from a ScopeSpans message. Also converts values to other types if specified.
         * @function toObject
         * @memberof otlp.ScopeSpans
         * @static
         * @param {otlp.ScopeSpans} message ScopeSpans
         * @param {$protobuf.IConversionOptions} [options] Conversion options
         * @returns {Object.<string,*>} Plain object
         */
        ScopeSpans.toObject = function (message, options, _depth) {
            if (!options)
                options = {};
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let object = {};
            if (options.arrays || options.defaults)
                object.spans = [];
            if (options.defaults) {
                object.scope = null;
                object.schemaUrl = "";
            }
            if (message.scope != null && $Object.hasOwnProperty.call(message, "scope"))
                object.scope = $root.otlp.InstrumentationScope.toObject(message.scope, options, _depth + 1);
            if (message.spans && message.spans.length) {
                object.spans = $Array(message.spans.length);
                for (let j = 0; j < message.spans.length; ++j)
                    object.spans[j] = $root.otlp.Span.toObject(message.spans[j], options, _depth + 1);
            }
            if (message.schemaUrl != null && $Object.hasOwnProperty.call(message, "schemaUrl"))
                object.schemaUrl = message.schemaUrl;
            return object;
        };

        /**
         * Converts this ScopeSpans to JSON.
         * @function toJSON
         * @memberof otlp.ScopeSpans
         * @instance
         * @returns {Object.<string,*>} JSON object
         */
        ScopeSpans.prototype.toJSON = function() {
            return ScopeSpans.toObject(this, $protobuf.util.toJSONOptions);
        };

        /**
         * Gets the type url for ScopeSpans
         * @function getTypeUrl
         * @memberof otlp.ScopeSpans
         * @static
         * @param {string} [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns {string} The type url
         */
        ScopeSpans.getTypeUrl = function(prefix) {
            if (prefix === $undefined)
                prefix = "type.googleapis.com";
            return prefix + "/otlp.ScopeSpans";
        };

        return ScopeSpans;
    })();

    otlp.Span = (function() {

        /**
         * Properties of a Span.
         * @typedef {Object} otlp.Span.$Properties
         * @property {Uint8Array|null} [traceId] Span traceId
         * @property {Uint8Array|null} [spanId] Span spanId
         * @property {string|null} [traceState] Span traceState
         * @property {Uint8Array|null} [parentSpanId] Span parentSpanId
         * @property {number|null} [flags] Span flags
         * @property {string|null} [name] Span name
         * @property {number|null} [kind] Span kind
         * @property {number|Long|null} [startTimeUnixNano] Span startTimeUnixNano
         * @property {number|Long|null} [endTimeUnixNano] Span endTimeUnixNano
         * @property {Array.<otlp.KeyValue.$Properties>|null} [attributes] Span attributes
         * @property {number|null} [droppedAttributesCount] Span droppedAttributesCount
         * @property {Array.<otlp.Span.Event.$Properties>|null} [events] Span events
         * @property {number|null} [droppedEventsCount] Span droppedEventsCount
         * @property {Array.<otlp.Span.Link.$Properties>|null} [links] Span links
         * @property {number|null} [droppedLinksCount] Span droppedLinksCount
         * @property {otlp.Status.$Properties|null} [status] Span status
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */

        /**
         * Properties of a Span.
         * @memberof otlp
         * @interface ISpan
         * @augments otlp.Span.$Properties
         * @deprecated Use otlp.Span.$Properties instead.
         */

        /**
         * Shape of a Span.
         * @typedef {{
         *   traceId?: Uint8Array|null;
         *   spanId?: Uint8Array|null;
         *   traceState?: string|null;
         *   parentSpanId?: Uint8Array|null;
         *   flags?: number|null;
         *   name?: string|null;
         *   kind?: number|null;
         *   startTimeUnixNano?: number|Long|null;
         *   endTimeUnixNano?: number|Long|null;
         *   attributes?: Array.<otlp.KeyValue.$Shape>|null;
         *   droppedAttributesCount?: number|null;
         *   events?: Array.<otlp.Span.Event.$Shape>|null;
         *   droppedEventsCount?: number|null;
         *   links?: Array.<otlp.Span.Link.$Shape>|null;
         *   droppedLinksCount?: number|null;
         *   status?: otlp.Status.$Shape|null;
         *   $unknowns?: Array.<Uint8Array>;
         * }} otlp.Span.$Shape
         */

        /**
         * Constructs a new Span.
         * @memberof otlp
         * @classdesc Represents a Span.
         * @constructor
         * @param {otlp.Span.$Properties=} [properties] Properties to set
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */
        const Span = function (properties) {
            this.attributes = [];
            this.events = [];
            this.links = [];
            if (properties)
                for (let keys = $Object.keys(properties), i = 0; i < keys.length; ++i)
                    if (properties[keys[i]] != null && keys[i] !== "__proto__")
                        this[keys[i]] = properties[keys[i]];
        };

        /**
         * Span traceId.
         * @member {Uint8Array} traceId
         * @memberof otlp.Span
         * @instance
         */
        Span.prototype.traceId = $util.newBuffer([]);

        /**
         * Span spanId.
         * @member {Uint8Array} spanId
         * @memberof otlp.Span
         * @instance
         */
        Span.prototype.spanId = $util.newBuffer([]);

        /**
         * Span traceState.
         * @member {string} traceState
         * @memberof otlp.Span
         * @instance
         */
        Span.prototype.traceState = "";

        /**
         * Span parentSpanId.
         * @member {Uint8Array} parentSpanId
         * @memberof otlp.Span
         * @instance
         */
        Span.prototype.parentSpanId = $util.newBuffer([]);

        /**
         * Span flags.
         * @member {number} flags
         * @memberof otlp.Span
         * @instance
         */
        Span.prototype.flags = 0;

        /**
         * Span name.
         * @member {string} name
         * @memberof otlp.Span
         * @instance
         */
        Span.prototype.name = "";

        /**
         * Span kind.
         * @member {number} kind
         * @memberof otlp.Span
         * @instance
         */
        Span.prototype.kind = 0;

        /**
         * Span startTimeUnixNano.
         * @member {number|Long} startTimeUnixNano
         * @memberof otlp.Span
         * @instance
         */
        Span.prototype.startTimeUnixNano = $util.Long ? $util.Long.fromBits(0,0,true) : 0;

        /**
         * Span endTimeUnixNano.
         * @member {number|Long} endTimeUnixNano
         * @memberof otlp.Span
         * @instance
         */
        Span.prototype.endTimeUnixNano = $util.Long ? $util.Long.fromBits(0,0,true) : 0;

        /**
         * Span attributes.
         * @member {Array.<otlp.KeyValue.$Properties>} attributes
         * @memberof otlp.Span
         * @instance
         */
        Span.prototype.attributes = $util.emptyArray;

        /**
         * Span droppedAttributesCount.
         * @member {number} droppedAttributesCount
         * @memberof otlp.Span
         * @instance
         */
        Span.prototype.droppedAttributesCount = 0;

        /**
         * Span events.
         * @member {Array.<otlp.Span.Event.$Properties>} events
         * @memberof otlp.Span
         * @instance
         */
        Span.prototype.events = $util.emptyArray;

        /**
         * Span droppedEventsCount.
         * @member {number} droppedEventsCount
         * @memberof otlp.Span
         * @instance
         */
        Span.prototype.droppedEventsCount = 0;

        /**
         * Span links.
         * @member {Array.<otlp.Span.Link.$Properties>} links
         * @memberof otlp.Span
         * @instance
         */
        Span.prototype.links = $util.emptyArray;

        /**
         * Span droppedLinksCount.
         * @member {number} droppedLinksCount
         * @memberof otlp.Span
         * @instance
         */
        Span.prototype.droppedLinksCount = 0;

        /**
         * Span status.
         * @member {otlp.Status.$Properties|null|undefined} status
         * @memberof otlp.Span
         * @instance
         */
        Span.prototype.status = null;

        /**
         * Encodes the specified Span message. Does not implicitly {@link otlp.Span.verify|verify} messages.
         * @function encode
         * @memberof otlp.Span
         * @static
         * @param {otlp.Span.$Properties} message Span message or plain object to encode
         * @param {$protobuf.Writer} [writer] Writer to encode to
         * @returns {$protobuf.Writer} Writer
         */
        Span.encode = function (message, writer, _depth) {
            if (!writer)
                writer = $Writer.create();
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            if (message.traceId != null && $Object.hasOwnProperty.call(message, "traceId") && message.traceId.length)
                writer.uint32(/* id 1, wireType 2 =*/10).bytes(message.traceId);
            if (message.spanId != null && $Object.hasOwnProperty.call(message, "spanId") && message.spanId.length)
                writer.uint32(/* id 2, wireType 2 =*/18).bytes(message.spanId);
            if (message.traceState != null && $Object.hasOwnProperty.call(message, "traceState") && message.traceState !== "")
                writer.uint32(/* id 3, wireType 2 =*/26).string(message.traceState);
            if (message.parentSpanId != null && $Object.hasOwnProperty.call(message, "parentSpanId") && message.parentSpanId.length)
                writer.uint32(/* id 4, wireType 2 =*/34).bytes(message.parentSpanId);
            if (message.name != null && $Object.hasOwnProperty.call(message, "name") && message.name !== "")
                writer.uint32(/* id 5, wireType 2 =*/42).string(message.name);
            if (message.kind != null && $Object.hasOwnProperty.call(message, "kind") && message.kind !== 0)
                writer.uint32(/* id 6, wireType 0 =*/48).int32(message.kind);
            if (message.startTimeUnixNano != null && $Object.hasOwnProperty.call(message, "startTimeUnixNano") && (typeof message.startTimeUnixNano === "object" ? message.startTimeUnixNano.low || message.startTimeUnixNano.high : message.startTimeUnixNano !== 0))
                writer.uint32(/* id 7, wireType 1 =*/57).fixed64(message.startTimeUnixNano);
            if (message.endTimeUnixNano != null && $Object.hasOwnProperty.call(message, "endTimeUnixNano") && (typeof message.endTimeUnixNano === "object" ? message.endTimeUnixNano.low || message.endTimeUnixNano.high : message.endTimeUnixNano !== 0))
                writer.uint32(/* id 8, wireType 1 =*/65).fixed64(message.endTimeUnixNano);
            if (message.attributes != null && message.attributes.length)
                for (let i = 0; i < message.attributes.length; ++i)
                    $root.otlp.KeyValue.encode(message.attributes[i], writer.uint32(/* id 9, wireType 2 =*/74).fork(), _depth + 1).ldelim();
            if (message.droppedAttributesCount != null && $Object.hasOwnProperty.call(message, "droppedAttributesCount") && message.droppedAttributesCount !== 0)
                writer.uint32(/* id 10, wireType 0 =*/80).uint32(message.droppedAttributesCount);
            if (message.events != null && message.events.length)
                for (let i = 0; i < message.events.length; ++i)
                    $root.otlp.Span.Event.encode(message.events[i], writer.uint32(/* id 11, wireType 2 =*/90).fork(), _depth + 1).ldelim();
            if (message.droppedEventsCount != null && $Object.hasOwnProperty.call(message, "droppedEventsCount") && message.droppedEventsCount !== 0)
                writer.uint32(/* id 12, wireType 0 =*/96).uint32(message.droppedEventsCount);
            if (message.links != null && message.links.length)
                for (let i = 0; i < message.links.length; ++i)
                    $root.otlp.Span.Link.encode(message.links[i], writer.uint32(/* id 13, wireType 2 =*/106).fork(), _depth + 1).ldelim();
            if (message.droppedLinksCount != null && $Object.hasOwnProperty.call(message, "droppedLinksCount") && message.droppedLinksCount !== 0)
                writer.uint32(/* id 14, wireType 0 =*/112).uint32(message.droppedLinksCount);
            if (message.status != null && $Object.hasOwnProperty.call(message, "status"))
                $root.otlp.Status.encode(message.status, writer.uint32(/* id 15, wireType 2 =*/122).fork(), _depth + 1).ldelim();
            if (message.flags != null && $Object.hasOwnProperty.call(message, "flags") && message.flags !== 0)
                writer.uint32(/* id 16, wireType 5 =*/133).fixed32(message.flags);
            if (message.$unknowns != null && $Object.hasOwnProperty.call(message, "$unknowns"))
                for (let i = 0; i < message.$unknowns.length; ++i)
                    writer.raw(message.$unknowns[i]);
            return writer;
        };

        /**
         * Decodes a Span message from the specified reader or buffer.
         * @function decode
         * @memberof otlp.Span
         * @static
         * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
         * @param {number} [length] Message length if known beforehand
         * @returns {otlp.Span & otlp.Span.$Shape} Span
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        Span.decode = function (reader, length, _end, _depth, _target) {
            if (!(reader instanceof $Reader))
                reader = $Reader.create(reader);
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $Reader.recursionLimit)
                throw $Error("max depth exceeded");
            let end, message, value;
            if (length === $undefined)
                end = reader.len;
            else {
                end = reader.pos + length;
                if (end > reader.len)
                    throw $RangeError("index out of range");
                length = reader.len;
                reader.len = end;
            }
            message = _target || new $root.otlp.Span();
            while (reader.pos < end) {
                let start = reader.pos;
                let tag = reader.tag();
                if (tag === _end) {
                    _end = $undefined;
                    break;
                }
                let wireType = tag & 7;
                switch (tag >>>= 3) {
                case 1: {
                        if (wireType !== 2)
                            break;
                        if ((value = reader.bytes()).length)
                            message.traceId = value;
                        else
                            delete message.traceId;
                        continue;
                    }
                case 2: {
                        if (wireType !== 2)
                            break;
                        if ((value = reader.bytes()).length)
                            message.spanId = value;
                        else
                            delete message.spanId;
                        continue;
                    }
                case 3: {
                        if (wireType !== 2)
                            break;
                        if ((value = reader.stringVerify()).length)
                            message.traceState = value;
                        else
                            delete message.traceState;
                        continue;
                    }
                case 4: {
                        if (wireType !== 2)
                            break;
                        if ((value = reader.bytes()).length)
                            message.parentSpanId = value;
                        else
                            delete message.parentSpanId;
                        continue;
                    }
                case 16: {
                        if (wireType !== 5)
                            break;
                        if (value = reader.fixed32())
                            message.flags = value;
                        else
                            delete message.flags;
                        continue;
                    }
                case 5: {
                        if (wireType !== 2)
                            break;
                        if ((value = reader.stringVerify()).length)
                            message.name = value;
                        else
                            delete message.name;
                        continue;
                    }
                case 6: {
                        if (wireType !== 0)
                            break;
                        if (value = reader.int32())
                            message.kind = value;
                        else
                            delete message.kind;
                        continue;
                    }
                case 7: {
                        if (wireType !== 1)
                            break;
                        if (typeof (value = reader.fixed64()) === "object" ? value.low || value.high : value !== 0)
                            message.startTimeUnixNano = value;
                        else
                            delete message.startTimeUnixNano;
                        continue;
                    }
                case 8: {
                        if (wireType !== 1)
                            break;
                        if (typeof (value = reader.fixed64()) === "object" ? value.low || value.high : value !== 0)
                            message.endTimeUnixNano = value;
                        else
                            delete message.endTimeUnixNano;
                        continue;
                    }
                case 9: {
                        if (wireType !== 2)
                            break;
                        if (!(message.attributes && message.attributes.length))
                            message.attributes = [];
                        message.attributes.push($root.otlp.KeyValue.decode(reader, reader.size(), $undefined, _depth + 1));
                        continue;
                    }
                case 10: {
                        if (wireType !== 0)
                            break;
                        if (value = reader.uint32())
                            message.droppedAttributesCount = value;
                        else
                            delete message.droppedAttributesCount;
                        continue;
                    }
                case 11: {
                        if (wireType !== 2)
                            break;
                        if (!(message.events && message.events.length))
                            message.events = [];
                        message.events.push($root.otlp.Span.Event.decode(reader, reader.size(), $undefined, _depth + 1));
                        continue;
                    }
                case 12: {
                        if (wireType !== 0)
                            break;
                        if (value = reader.uint32())
                            message.droppedEventsCount = value;
                        else
                            delete message.droppedEventsCount;
                        continue;
                    }
                case 13: {
                        if (wireType !== 2)
                            break;
                        if (!(message.links && message.links.length))
                            message.links = [];
                        message.links.push($root.otlp.Span.Link.decode(reader, reader.size(), $undefined, _depth + 1));
                        continue;
                    }
                case 14: {
                        if (wireType !== 0)
                            break;
                        if (value = reader.uint32())
                            message.droppedLinksCount = value;
                        else
                            delete message.droppedLinksCount;
                        continue;
                    }
                case 15: {
                        if (wireType !== 2)
                            break;
                        message.status = $root.otlp.Status.decode(reader, reader.size(), $undefined, _depth + 1, message.status);
                        continue;
                    }
                }
                reader.skipType(wireType, _depth, tag);
                if (!reader.discardUnknown) {
                    $util.makeProp(message, "$unknowns", false);
                    (message.$unknowns || (message.$unknowns = [])).push(reader.raw(start, reader.pos));
                }
            }
            if (length !== $undefined) {
                if (reader.pos !== end)
                    throw $RangeError("index out of range");
                reader.len = length;
            }
            if (_end !== $undefined)
                throw $Error("missing end group");
            return message;
        };

        /**
         * Creates a Span message from a plain object. Also converts values to their respective internal types.
         * @function fromObject
         * @memberof otlp.Span
         * @static
         * @param {Object.<string,*>} object Plain object
         * @returns {otlp.Span} Span
         */
        Span.fromObject = function (object, _depth) {
            if (object instanceof $root.otlp.Span)
                return object;
            if (!$util.isObject(object))
                throw $TypeError(".otlp.Span: object expected");
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let message = new $root.otlp.Span();
            if (object.traceId != null)
                if (object.traceId.length)
                    if (typeof object.traceId === "string")
                        $util.base64.decode(object.traceId, message.traceId = $util.newBuffer($util.base64.length(object.traceId)), 0);
                    else if (object.traceId.length >= 0)
                        message.traceId = object.traceId;
            if (object.spanId != null)
                if (object.spanId.length)
                    if (typeof object.spanId === "string")
                        $util.base64.decode(object.spanId, message.spanId = $util.newBuffer($util.base64.length(object.spanId)), 0);
                    else if (object.spanId.length >= 0)
                        message.spanId = object.spanId;
            if (object.traceState != null)
                if (typeof object.traceState !== "string" || object.traceState.length)
                    message.traceState = $String(object.traceState);
            if (object.parentSpanId != null)
                if (object.parentSpanId.length)
                    if (typeof object.parentSpanId === "string")
                        $util.base64.decode(object.parentSpanId, message.parentSpanId = $util.newBuffer($util.base64.length(object.parentSpanId)), 0);
                    else if (object.parentSpanId.length >= 0)
                        message.parentSpanId = object.parentSpanId;
            if (object.flags != null)
                if ($Number(object.flags) !== 0)
                    message.flags = object.flags >>> 0;
            if (object.name != null)
                if (typeof object.name !== "string" || object.name.length)
                    message.name = $String(object.name);
            if (object.kind != null)
                if ($Number(object.kind) !== 0)
                    message.kind = object.kind | 0;
            if (object.startTimeUnixNano != null)
                if (typeof object.startTimeUnixNano === "object" ? object.startTimeUnixNano.low || object.startTimeUnixNano.high : $Number(object.startTimeUnixNano) !== 0)
                    if ($util.Long)
                        message.startTimeUnixNano = $util.Long.fromValue(object.startTimeUnixNano, true);
                    else if (typeof object.startTimeUnixNano === "string")
                        message.startTimeUnixNano = $parseInt(object.startTimeUnixNano, 10);
                    else if (typeof object.startTimeUnixNano === "number")
                        message.startTimeUnixNano = object.startTimeUnixNano;
                    else if (typeof object.startTimeUnixNano === "object")
                        message.startTimeUnixNano = new $util.LongBits(object.startTimeUnixNano.low >>> 0, object.startTimeUnixNano.high >>> 0).toNumber(true);
            if (object.endTimeUnixNano != null)
                if (typeof object.endTimeUnixNano === "object" ? object.endTimeUnixNano.low || object.endTimeUnixNano.high : $Number(object.endTimeUnixNano) !== 0)
                    if ($util.Long)
                        message.endTimeUnixNano = $util.Long.fromValue(object.endTimeUnixNano, true);
                    else if (typeof object.endTimeUnixNano === "string")
                        message.endTimeUnixNano = $parseInt(object.endTimeUnixNano, 10);
                    else if (typeof object.endTimeUnixNano === "number")
                        message.endTimeUnixNano = object.endTimeUnixNano;
                    else if (typeof object.endTimeUnixNano === "object")
                        message.endTimeUnixNano = new $util.LongBits(object.endTimeUnixNano.low >>> 0, object.endTimeUnixNano.high >>> 0).toNumber(true);
            if (object.attributes) {
                if (!$Array.isArray(object.attributes))
                    throw $TypeError(".otlp.Span.attributes: array expected");
                message.attributes = $Array(object.attributes.length);
                for (let i = 0; i < object.attributes.length; ++i) {
                    if (!$util.isObject(object.attributes[i]))
                        throw $TypeError(".otlp.Span.attributes: object expected");
                    message.attributes[i] = $root.otlp.KeyValue.fromObject(object.attributes[i], _depth + 1);
                }
            }
            if (object.droppedAttributesCount != null)
                if ($Number(object.droppedAttributesCount) !== 0)
                    message.droppedAttributesCount = object.droppedAttributesCount >>> 0;
            if (object.events) {
                if (!$Array.isArray(object.events))
                    throw $TypeError(".otlp.Span.events: array expected");
                message.events = $Array(object.events.length);
                for (let i = 0; i < object.events.length; ++i) {
                    if (!$util.isObject(object.events[i]))
                        throw $TypeError(".otlp.Span.events: object expected");
                    message.events[i] = $root.otlp.Span.Event.fromObject(object.events[i], _depth + 1);
                }
            }
            if (object.droppedEventsCount != null)
                if ($Number(object.droppedEventsCount) !== 0)
                    message.droppedEventsCount = object.droppedEventsCount >>> 0;
            if (object.links) {
                if (!$Array.isArray(object.links))
                    throw $TypeError(".otlp.Span.links: array expected");
                message.links = $Array(object.links.length);
                for (let i = 0; i < object.links.length; ++i) {
                    if (!$util.isObject(object.links[i]))
                        throw $TypeError(".otlp.Span.links: object expected");
                    message.links[i] = $root.otlp.Span.Link.fromObject(object.links[i], _depth + 1);
                }
            }
            if (object.droppedLinksCount != null)
                if ($Number(object.droppedLinksCount) !== 0)
                    message.droppedLinksCount = object.droppedLinksCount >>> 0;
            if (object.status != null) {
                if (!$util.isObject(object.status))
                    throw $TypeError(".otlp.Span.status: object expected");
                message.status = $root.otlp.Status.fromObject(object.status, _depth + 1);
            }
            return message;
        };

        /**
         * Creates a plain object from a Span message. Also converts values to other types if specified.
         * @function toObject
         * @memberof otlp.Span
         * @static
         * @param {otlp.Span} message Span
         * @param {$protobuf.IConversionOptions} [options] Conversion options
         * @returns {Object.<string,*>} Plain object
         */
        Span.toObject = function (message, options, _depth) {
            if (!options)
                options = {};
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let object = {};
            if (options.arrays || options.defaults) {
                object.attributes = [];
                object.events = [];
                object.links = [];
            }
            if (options.defaults) {
                if (options.bytes === $String)
                    object.traceId = "";
                else {
                    object.traceId = [];
                    if (options.bytes !== $Array)
                        object.traceId = $util.newBuffer(object.traceId);
                }
                if (options.bytes === $String)
                    object.spanId = "";
                else {
                    object.spanId = [];
                    if (options.bytes !== $Array)
                        object.spanId = $util.newBuffer(object.spanId);
                }
                object.traceState = "";
                if (options.bytes === $String)
                    object.parentSpanId = "";
                else {
                    object.parentSpanId = [];
                    if (options.bytes !== $Array)
                        object.parentSpanId = $util.newBuffer(object.parentSpanId);
                }
                object.name = "";
                object.kind = 0;
                if ($util.Long) {
                    let long = new $util.Long(0, 0, true);
                    object.startTimeUnixNano = options.longs === $String ? long.toString() : options.longs === $Number ? long.toNumber() : typeof $BigInt !== "undefined" && options.longs === $BigInt ? long.toBigInt() : long;
                } else
                    object.startTimeUnixNano = options.longs === $String ? "0" : typeof $BigInt !== "undefined" && options.longs === $BigInt ? $BigInt("0") : 0;
                if ($util.Long) {
                    let long = new $util.Long(0, 0, true);
                    object.endTimeUnixNano = options.longs === $String ? long.toString() : options.longs === $Number ? long.toNumber() : typeof $BigInt !== "undefined" && options.longs === $BigInt ? long.toBigInt() : long;
                } else
                    object.endTimeUnixNano = options.longs === $String ? "0" : typeof $BigInt !== "undefined" && options.longs === $BigInt ? $BigInt("0") : 0;
                object.droppedAttributesCount = 0;
                object.droppedEventsCount = 0;
                object.droppedLinksCount = 0;
                object.status = null;
                object.flags = 0;
            }
            if (message.traceId != null && $Object.hasOwnProperty.call(message, "traceId"))
                object.traceId = options.bytes === $String ? $util.base64.encode(message.traceId, 0, message.traceId.length) : options.bytes === $Array ? $Array.prototype.slice.call(message.traceId) : message.traceId;
            if (message.spanId != null && $Object.hasOwnProperty.call(message, "spanId"))
                object.spanId = options.bytes === $String ? $util.base64.encode(message.spanId, 0, message.spanId.length) : options.bytes === $Array ? $Array.prototype.slice.call(message.spanId) : message.spanId;
            if (message.traceState != null && $Object.hasOwnProperty.call(message, "traceState"))
                object.traceState = message.traceState;
            if (message.parentSpanId != null && $Object.hasOwnProperty.call(message, "parentSpanId"))
                object.parentSpanId = options.bytes === $String ? $util.base64.encode(message.parentSpanId, 0, message.parentSpanId.length) : options.bytes === $Array ? $Array.prototype.slice.call(message.parentSpanId) : message.parentSpanId;
            if (message.name != null && $Object.hasOwnProperty.call(message, "name"))
                object.name = message.name;
            if (message.kind != null && $Object.hasOwnProperty.call(message, "kind"))
                object.kind = message.kind;
            if (message.startTimeUnixNano != null && $Object.hasOwnProperty.call(message, "startTimeUnixNano"))
                if (typeof $BigInt !== "undefined" && options.longs === $BigInt)
                    object.startTimeUnixNano = typeof message.startTimeUnixNano === "number" ? $BigInt(message.startTimeUnixNano) : $util.Long.fromBits(message.startTimeUnixNano.low >>> 0, message.startTimeUnixNano.high >>> 0, true).toBigInt();
                else if (typeof message.startTimeUnixNano === "number")
                    object.startTimeUnixNano = options.longs === $String ? $String(message.startTimeUnixNano) : message.startTimeUnixNano;
                else
                    object.startTimeUnixNano = options.longs === $String ? $util.Long.prototype.toString.call(message.startTimeUnixNano) : options.longs === $Number ? new $util.LongBits(message.startTimeUnixNano.low >>> 0, message.startTimeUnixNano.high >>> 0).toNumber(true) : message.startTimeUnixNano;
            if (message.endTimeUnixNano != null && $Object.hasOwnProperty.call(message, "endTimeUnixNano"))
                if (typeof $BigInt !== "undefined" && options.longs === $BigInt)
                    object.endTimeUnixNano = typeof message.endTimeUnixNano === "number" ? $BigInt(message.endTimeUnixNano) : $util.Long.fromBits(message.endTimeUnixNano.low >>> 0, message.endTimeUnixNano.high >>> 0, true).toBigInt();
                else if (typeof message.endTimeUnixNano === "number")
                    object.endTimeUnixNano = options.longs === $String ? $String(message.endTimeUnixNano) : message.endTimeUnixNano;
                else
                    object.endTimeUnixNano = options.longs === $String ? $util.Long.prototype.toString.call(message.endTimeUnixNano) : options.longs === $Number ? new $util.LongBits(message.endTimeUnixNano.low >>> 0, message.endTimeUnixNano.high >>> 0).toNumber(true) : message.endTimeUnixNano;
            if (message.attributes && message.attributes.length) {
                object.attributes = $Array(message.attributes.length);
                for (let j = 0; j < message.attributes.length; ++j)
                    object.attributes[j] = $root.otlp.KeyValue.toObject(message.attributes[j], options, _depth + 1);
            }
            if (message.droppedAttributesCount != null && $Object.hasOwnProperty.call(message, "droppedAttributesCount"))
                object.droppedAttributesCount = message.droppedAttributesCount;
            if (message.events && message.events.length) {
                object.events = $Array(message.events.length);
                for (let j = 0; j < message.events.length; ++j)
                    object.events[j] = $root.otlp.Span.Event.toObject(message.events[j], options, _depth + 1);
            }
            if (message.droppedEventsCount != null && $Object.hasOwnProperty.call(message, "droppedEventsCount"))
                object.droppedEventsCount = message.droppedEventsCount;
            if (message.links && message.links.length) {
                object.links = $Array(message.links.length);
                for (let j = 0; j < message.links.length; ++j)
                    object.links[j] = $root.otlp.Span.Link.toObject(message.links[j], options, _depth + 1);
            }
            if (message.droppedLinksCount != null && $Object.hasOwnProperty.call(message, "droppedLinksCount"))
                object.droppedLinksCount = message.droppedLinksCount;
            if (message.status != null && $Object.hasOwnProperty.call(message, "status"))
                object.status = $root.otlp.Status.toObject(message.status, options, _depth + 1);
            if (message.flags != null && $Object.hasOwnProperty.call(message, "flags"))
                object.flags = message.flags;
            return object;
        };

        /**
         * Converts this Span to JSON.
         * @function toJSON
         * @memberof otlp.Span
         * @instance
         * @returns {Object.<string,*>} JSON object
         */
        Span.prototype.toJSON = function() {
            return Span.toObject(this, $protobuf.util.toJSONOptions);
        };

        /**
         * Gets the type url for Span
         * @function getTypeUrl
         * @memberof otlp.Span
         * @static
         * @param {string} [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns {string} The type url
         */
        Span.getTypeUrl = function(prefix) {
            if (prefix === $undefined)
                prefix = "type.googleapis.com";
            return prefix + "/otlp.Span";
        };

        Span.Event = (function() {

            /**
             * Properties of an Event.
             * @typedef {Object} otlp.Span.Event.$Properties
             * @property {number|Long|null} [timeUnixNano] Event timeUnixNano
             * @property {string|null} [name] Event name
             * @property {Array.<otlp.KeyValue.$Properties>|null} [attributes] Event attributes
             * @property {number|null} [droppedAttributesCount] Event droppedAttributesCount
             * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
             */

            /**
             * Properties of an Event.
             * @memberof otlp.Span
             * @interface IEvent
             * @augments otlp.Span.Event.$Properties
             * @deprecated Use otlp.Span.Event.$Properties instead.
             */

            /**
             * Shape of an Event.
             * @typedef {{
             *   timeUnixNano?: number|Long|null;
             *   name?: string|null;
             *   attributes?: Array.<otlp.KeyValue.$Shape>|null;
             *   droppedAttributesCount?: number|null;
             *   $unknowns?: Array.<Uint8Array>;
             * }} otlp.Span.Event.$Shape
             */

            /**
             * Constructs a new Event.
             * @memberof otlp.Span
             * @classdesc Represents an Event.
             * @constructor
             * @param {otlp.Span.Event.$Properties=} [properties] Properties to set
             * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
             */
            const Event = function (properties) {
                this.attributes = [];
                if (properties)
                    for (let keys = $Object.keys(properties), i = 0; i < keys.length; ++i)
                        if (properties[keys[i]] != null && keys[i] !== "__proto__")
                            this[keys[i]] = properties[keys[i]];
            };

            /**
             * Event timeUnixNano.
             * @member {number|Long} timeUnixNano
             * @memberof otlp.Span.Event
             * @instance
             */
            Event.prototype.timeUnixNano = $util.Long ? $util.Long.fromBits(0,0,true) : 0;

            /**
             * Event name.
             * @member {string} name
             * @memberof otlp.Span.Event
             * @instance
             */
            Event.prototype.name = "";

            /**
             * Event attributes.
             * @member {Array.<otlp.KeyValue.$Properties>} attributes
             * @memberof otlp.Span.Event
             * @instance
             */
            Event.prototype.attributes = $util.emptyArray;

            /**
             * Event droppedAttributesCount.
             * @member {number} droppedAttributesCount
             * @memberof otlp.Span.Event
             * @instance
             */
            Event.prototype.droppedAttributesCount = 0;

            /**
             * Encodes the specified Event message. Does not implicitly {@link otlp.Span.Event.verify|verify} messages.
             * @function encode
             * @memberof otlp.Span.Event
             * @static
             * @param {otlp.Span.Event.$Properties} message Event message or plain object to encode
             * @param {$protobuf.Writer} [writer] Writer to encode to
             * @returns {$protobuf.Writer} Writer
             */
            Event.encode = function (message, writer, _depth) {
                if (!writer)
                    writer = $Writer.create();
                if (_depth === $undefined)
                    _depth = 0;
                if (_depth > $util.recursionLimit)
                    throw $Error("max depth exceeded");
                if (message.timeUnixNano != null && $Object.hasOwnProperty.call(message, "timeUnixNano") && (typeof message.timeUnixNano === "object" ? message.timeUnixNano.low || message.timeUnixNano.high : message.timeUnixNano !== 0))
                    writer.uint32(/* id 1, wireType 1 =*/9).fixed64(message.timeUnixNano);
                if (message.name != null && $Object.hasOwnProperty.call(message, "name") && message.name !== "")
                    writer.uint32(/* id 2, wireType 2 =*/18).string(message.name);
                if (message.attributes != null && message.attributes.length)
                    for (let i = 0; i < message.attributes.length; ++i)
                        $root.otlp.KeyValue.encode(message.attributes[i], writer.uint32(/* id 3, wireType 2 =*/26).fork(), _depth + 1).ldelim();
                if (message.droppedAttributesCount != null && $Object.hasOwnProperty.call(message, "droppedAttributesCount") && message.droppedAttributesCount !== 0)
                    writer.uint32(/* id 4, wireType 0 =*/32).uint32(message.droppedAttributesCount);
                if (message.$unknowns != null && $Object.hasOwnProperty.call(message, "$unknowns"))
                    for (let i = 0; i < message.$unknowns.length; ++i)
                        writer.raw(message.$unknowns[i]);
                return writer;
            };

            /**
             * Decodes an Event message from the specified reader or buffer.
             * @function decode
             * @memberof otlp.Span.Event
             * @static
             * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
             * @param {number} [length] Message length if known beforehand
             * @returns {otlp.Span.Event & otlp.Span.Event.$Shape} Event
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            Event.decode = function (reader, length, _end, _depth, _target) {
                if (!(reader instanceof $Reader))
                    reader = $Reader.create(reader);
                if (_depth === $undefined)
                    _depth = 0;
                if (_depth > $Reader.recursionLimit)
                    throw $Error("max depth exceeded");
                let end, message, value;
                if (length === $undefined)
                    end = reader.len;
                else {
                    end = reader.pos + length;
                    if (end > reader.len)
                        throw $RangeError("index out of range");
                    length = reader.len;
                    reader.len = end;
                }
                message = _target || new $root.otlp.Span.Event();
                while (reader.pos < end) {
                    let start = reader.pos;
                    let tag = reader.tag();
                    if (tag === _end) {
                        _end = $undefined;
                        break;
                    }
                    let wireType = tag & 7;
                    switch (tag >>>= 3) {
                    case 1: {
                            if (wireType !== 1)
                                break;
                            if (typeof (value = reader.fixed64()) === "object" ? value.low || value.high : value !== 0)
                                message.timeUnixNano = value;
                            else
                                delete message.timeUnixNano;
                            continue;
                        }
                    case 2: {
                            if (wireType !== 2)
                                break;
                            if ((value = reader.stringVerify()).length)
                                message.name = value;
                            else
                                delete message.name;
                            continue;
                        }
                    case 3: {
                            if (wireType !== 2)
                                break;
                            if (!(message.attributes && message.attributes.length))
                                message.attributes = [];
                            message.attributes.push($root.otlp.KeyValue.decode(reader, reader.size(), $undefined, _depth + 1));
                            continue;
                        }
                    case 4: {
                            if (wireType !== 0)
                                break;
                            if (value = reader.uint32())
                                message.droppedAttributesCount = value;
                            else
                                delete message.droppedAttributesCount;
                            continue;
                        }
                    }
                    reader.skipType(wireType, _depth, tag);
                    if (!reader.discardUnknown) {
                        $util.makeProp(message, "$unknowns", false);
                        (message.$unknowns || (message.$unknowns = [])).push(reader.raw(start, reader.pos));
                    }
                }
                if (length !== $undefined) {
                    if (reader.pos !== end)
                        throw $RangeError("index out of range");
                    reader.len = length;
                }
                if (_end !== $undefined)
                    throw $Error("missing end group");
                return message;
            };

            /**
             * Creates an Event message from a plain object. Also converts values to their respective internal types.
             * @function fromObject
             * @memberof otlp.Span.Event
             * @static
             * @param {Object.<string,*>} object Plain object
             * @returns {otlp.Span.Event} Event
             */
            Event.fromObject = function (object, _depth) {
                if (object instanceof $root.otlp.Span.Event)
                    return object;
                if (!$util.isObject(object))
                    throw $TypeError(".otlp.Span.Event: object expected");
                if (_depth === $undefined)
                    _depth = 0;
                if (_depth > $util.recursionLimit)
                    throw $Error("max depth exceeded");
                let message = new $root.otlp.Span.Event();
                if (object.timeUnixNano != null)
                    if (typeof object.timeUnixNano === "object" ? object.timeUnixNano.low || object.timeUnixNano.high : $Number(object.timeUnixNano) !== 0)
                        if ($util.Long)
                            message.timeUnixNano = $util.Long.fromValue(object.timeUnixNano, true);
                        else if (typeof object.timeUnixNano === "string")
                            message.timeUnixNano = $parseInt(object.timeUnixNano, 10);
                        else if (typeof object.timeUnixNano === "number")
                            message.timeUnixNano = object.timeUnixNano;
                        else if (typeof object.timeUnixNano === "object")
                            message.timeUnixNano = new $util.LongBits(object.timeUnixNano.low >>> 0, object.timeUnixNano.high >>> 0).toNumber(true);
                if (object.name != null)
                    if (typeof object.name !== "string" || object.name.length)
                        message.name = $String(object.name);
                if (object.attributes) {
                    if (!$Array.isArray(object.attributes))
                        throw $TypeError(".otlp.Span.Event.attributes: array expected");
                    message.attributes = $Array(object.attributes.length);
                    for (let i = 0; i < object.attributes.length; ++i) {
                        if (!$util.isObject(object.attributes[i]))
                            throw $TypeError(".otlp.Span.Event.attributes: object expected");
                        message.attributes[i] = $root.otlp.KeyValue.fromObject(object.attributes[i], _depth + 1);
                    }
                }
                if (object.droppedAttributesCount != null)
                    if ($Number(object.droppedAttributesCount) !== 0)
                        message.droppedAttributesCount = object.droppedAttributesCount >>> 0;
                return message;
            };

            /**
             * Creates a plain object from an Event message. Also converts values to other types if specified.
             * @function toObject
             * @memberof otlp.Span.Event
             * @static
             * @param {otlp.Span.Event} message Event
             * @param {$protobuf.IConversionOptions} [options] Conversion options
             * @returns {Object.<string,*>} Plain object
             */
            Event.toObject = function (message, options, _depth) {
                if (!options)
                    options = {};
                if (_depth === $undefined)
                    _depth = 0;
                if (_depth > $util.recursionLimit)
                    throw $Error("max depth exceeded");
                let object = {};
                if (options.arrays || options.defaults)
                    object.attributes = [];
                if (options.defaults) {
                    if ($util.Long) {
                        let long = new $util.Long(0, 0, true);
                        object.timeUnixNano = options.longs === $String ? long.toString() : options.longs === $Number ? long.toNumber() : typeof $BigInt !== "undefined" && options.longs === $BigInt ? long.toBigInt() : long;
                    } else
                        object.timeUnixNano = options.longs === $String ? "0" : typeof $BigInt !== "undefined" && options.longs === $BigInt ? $BigInt("0") : 0;
                    object.name = "";
                    object.droppedAttributesCount = 0;
                }
                if (message.timeUnixNano != null && $Object.hasOwnProperty.call(message, "timeUnixNano"))
                    if (typeof $BigInt !== "undefined" && options.longs === $BigInt)
                        object.timeUnixNano = typeof message.timeUnixNano === "number" ? $BigInt(message.timeUnixNano) : $util.Long.fromBits(message.timeUnixNano.low >>> 0, message.timeUnixNano.high >>> 0, true).toBigInt();
                    else if (typeof message.timeUnixNano === "number")
                        object.timeUnixNano = options.longs === $String ? $String(message.timeUnixNano) : message.timeUnixNano;
                    else
                        object.timeUnixNano = options.longs === $String ? $util.Long.prototype.toString.call(message.timeUnixNano) : options.longs === $Number ? new $util.LongBits(message.timeUnixNano.low >>> 0, message.timeUnixNano.high >>> 0).toNumber(true) : message.timeUnixNano;
                if (message.name != null && $Object.hasOwnProperty.call(message, "name"))
                    object.name = message.name;
                if (message.attributes && message.attributes.length) {
                    object.attributes = $Array(message.attributes.length);
                    for (let j = 0; j < message.attributes.length; ++j)
                        object.attributes[j] = $root.otlp.KeyValue.toObject(message.attributes[j], options, _depth + 1);
                }
                if (message.droppedAttributesCount != null && $Object.hasOwnProperty.call(message, "droppedAttributesCount"))
                    object.droppedAttributesCount = message.droppedAttributesCount;
                return object;
            };

            /**
             * Converts this Event to JSON.
             * @function toJSON
             * @memberof otlp.Span.Event
             * @instance
             * @returns {Object.<string,*>} JSON object
             */
            Event.prototype.toJSON = function() {
                return Event.toObject(this, $protobuf.util.toJSONOptions);
            };

            /**
             * Gets the type url for Event
             * @function getTypeUrl
             * @memberof otlp.Span.Event
             * @static
             * @param {string} [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
             * @returns {string} The type url
             */
            Event.getTypeUrl = function(prefix) {
                if (prefix === $undefined)
                    prefix = "type.googleapis.com";
                return prefix + "/otlp.Span.Event";
            };

            return Event;
        })();

        Span.Link = (function() {

            /**
             * Properties of a Link.
             * @typedef {Object} otlp.Span.Link.$Properties
             * @property {Uint8Array|null} [traceId] Link traceId
             * @property {Uint8Array|null} [spanId] Link spanId
             * @property {string|null} [traceState] Link traceState
             * @property {Array.<otlp.KeyValue.$Properties>|null} [attributes] Link attributes
             * @property {number|null} [droppedAttributesCount] Link droppedAttributesCount
             * @property {number|null} [flags] Link flags
             * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
             */

            /**
             * Properties of a Link.
             * @memberof otlp.Span
             * @interface ILink
             * @augments otlp.Span.Link.$Properties
             * @deprecated Use otlp.Span.Link.$Properties instead.
             */

            /**
             * Shape of a Link.
             * @typedef {{
             *   traceId?: Uint8Array|null;
             *   spanId?: Uint8Array|null;
             *   traceState?: string|null;
             *   attributes?: Array.<otlp.KeyValue.$Shape>|null;
             *   droppedAttributesCount?: number|null;
             *   flags?: number|null;
             *   $unknowns?: Array.<Uint8Array>;
             * }} otlp.Span.Link.$Shape
             */

            /**
             * Constructs a new Link.
             * @memberof otlp.Span
             * @classdesc Represents a Link.
             * @constructor
             * @param {otlp.Span.Link.$Properties=} [properties] Properties to set
             * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
             */
            const Link = function (properties) {
                this.attributes = [];
                if (properties)
                    for (let keys = $Object.keys(properties), i = 0; i < keys.length; ++i)
                        if (properties[keys[i]] != null && keys[i] !== "__proto__")
                            this[keys[i]] = properties[keys[i]];
            };

            /**
             * Link traceId.
             * @member {Uint8Array} traceId
             * @memberof otlp.Span.Link
             * @instance
             */
            Link.prototype.traceId = $util.newBuffer([]);

            /**
             * Link spanId.
             * @member {Uint8Array} spanId
             * @memberof otlp.Span.Link
             * @instance
             */
            Link.prototype.spanId = $util.newBuffer([]);

            /**
             * Link traceState.
             * @member {string} traceState
             * @memberof otlp.Span.Link
             * @instance
             */
            Link.prototype.traceState = "";

            /**
             * Link attributes.
             * @member {Array.<otlp.KeyValue.$Properties>} attributes
             * @memberof otlp.Span.Link
             * @instance
             */
            Link.prototype.attributes = $util.emptyArray;

            /**
             * Link droppedAttributesCount.
             * @member {number} droppedAttributesCount
             * @memberof otlp.Span.Link
             * @instance
             */
            Link.prototype.droppedAttributesCount = 0;

            /**
             * Link flags.
             * @member {number} flags
             * @memberof otlp.Span.Link
             * @instance
             */
            Link.prototype.flags = 0;

            /**
             * Encodes the specified Link message. Does not implicitly {@link otlp.Span.Link.verify|verify} messages.
             * @function encode
             * @memberof otlp.Span.Link
             * @static
             * @param {otlp.Span.Link.$Properties} message Link message or plain object to encode
             * @param {$protobuf.Writer} [writer] Writer to encode to
             * @returns {$protobuf.Writer} Writer
             */
            Link.encode = function (message, writer, _depth) {
                if (!writer)
                    writer = $Writer.create();
                if (_depth === $undefined)
                    _depth = 0;
                if (_depth > $util.recursionLimit)
                    throw $Error("max depth exceeded");
                if (message.traceId != null && $Object.hasOwnProperty.call(message, "traceId") && message.traceId.length)
                    writer.uint32(/* id 1, wireType 2 =*/10).bytes(message.traceId);
                if (message.spanId != null && $Object.hasOwnProperty.call(message, "spanId") && message.spanId.length)
                    writer.uint32(/* id 2, wireType 2 =*/18).bytes(message.spanId);
                if (message.traceState != null && $Object.hasOwnProperty.call(message, "traceState") && message.traceState !== "")
                    writer.uint32(/* id 3, wireType 2 =*/26).string(message.traceState);
                if (message.attributes != null && message.attributes.length)
                    for (let i = 0; i < message.attributes.length; ++i)
                        $root.otlp.KeyValue.encode(message.attributes[i], writer.uint32(/* id 4, wireType 2 =*/34).fork(), _depth + 1).ldelim();
                if (message.droppedAttributesCount != null && $Object.hasOwnProperty.call(message, "droppedAttributesCount") && message.droppedAttributesCount !== 0)
                    writer.uint32(/* id 5, wireType 0 =*/40).uint32(message.droppedAttributesCount);
                if (message.flags != null && $Object.hasOwnProperty.call(message, "flags") && message.flags !== 0)
                    writer.uint32(/* id 6, wireType 5 =*/53).fixed32(message.flags);
                if (message.$unknowns != null && $Object.hasOwnProperty.call(message, "$unknowns"))
                    for (let i = 0; i < message.$unknowns.length; ++i)
                        writer.raw(message.$unknowns[i]);
                return writer;
            };

            /**
             * Decodes a Link message from the specified reader or buffer.
             * @function decode
             * @memberof otlp.Span.Link
             * @static
             * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
             * @param {number} [length] Message length if known beforehand
             * @returns {otlp.Span.Link & otlp.Span.Link.$Shape} Link
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            Link.decode = function (reader, length, _end, _depth, _target) {
                if (!(reader instanceof $Reader))
                    reader = $Reader.create(reader);
                if (_depth === $undefined)
                    _depth = 0;
                if (_depth > $Reader.recursionLimit)
                    throw $Error("max depth exceeded");
                let end, message, value;
                if (length === $undefined)
                    end = reader.len;
                else {
                    end = reader.pos + length;
                    if (end > reader.len)
                        throw $RangeError("index out of range");
                    length = reader.len;
                    reader.len = end;
                }
                message = _target || new $root.otlp.Span.Link();
                while (reader.pos < end) {
                    let start = reader.pos;
                    let tag = reader.tag();
                    if (tag === _end) {
                        _end = $undefined;
                        break;
                    }
                    let wireType = tag & 7;
                    switch (tag >>>= 3) {
                    case 1: {
                            if (wireType !== 2)
                                break;
                            if ((value = reader.bytes()).length)
                                message.traceId = value;
                            else
                                delete message.traceId;
                            continue;
                        }
                    case 2: {
                            if (wireType !== 2)
                                break;
                            if ((value = reader.bytes()).length)
                                message.spanId = value;
                            else
                                delete message.spanId;
                            continue;
                        }
                    case 3: {
                            if (wireType !== 2)
                                break;
                            if ((value = reader.stringVerify()).length)
                                message.traceState = value;
                            else
                                delete message.traceState;
                            continue;
                        }
                    case 4: {
                            if (wireType !== 2)
                                break;
                            if (!(message.attributes && message.attributes.length))
                                message.attributes = [];
                            message.attributes.push($root.otlp.KeyValue.decode(reader, reader.size(), $undefined, _depth + 1));
                            continue;
                        }
                    case 5: {
                            if (wireType !== 0)
                                break;
                            if (value = reader.uint32())
                                message.droppedAttributesCount = value;
                            else
                                delete message.droppedAttributesCount;
                            continue;
                        }
                    case 6: {
                            if (wireType !== 5)
                                break;
                            if (value = reader.fixed32())
                                message.flags = value;
                            else
                                delete message.flags;
                            continue;
                        }
                    }
                    reader.skipType(wireType, _depth, tag);
                    if (!reader.discardUnknown) {
                        $util.makeProp(message, "$unknowns", false);
                        (message.$unknowns || (message.$unknowns = [])).push(reader.raw(start, reader.pos));
                    }
                }
                if (length !== $undefined) {
                    if (reader.pos !== end)
                        throw $RangeError("index out of range");
                    reader.len = length;
                }
                if (_end !== $undefined)
                    throw $Error("missing end group");
                return message;
            };

            /**
             * Creates a Link message from a plain object. Also converts values to their respective internal types.
             * @function fromObject
             * @memberof otlp.Span.Link
             * @static
             * @param {Object.<string,*>} object Plain object
             * @returns {otlp.Span.Link} Link
             */
            Link.fromObject = function (object, _depth) {
                if (object instanceof $root.otlp.Span.Link)
                    return object;
                if (!$util.isObject(object))
                    throw $TypeError(".otlp.Span.Link: object expected");
                if (_depth === $undefined)
                    _depth = 0;
                if (_depth > $util.recursionLimit)
                    throw $Error("max depth exceeded");
                let message = new $root.otlp.Span.Link();
                if (object.traceId != null)
                    if (object.traceId.length)
                        if (typeof object.traceId === "string")
                            $util.base64.decode(object.traceId, message.traceId = $util.newBuffer($util.base64.length(object.traceId)), 0);
                        else if (object.traceId.length >= 0)
                            message.traceId = object.traceId;
                if (object.spanId != null)
                    if (object.spanId.length)
                        if (typeof object.spanId === "string")
                            $util.base64.decode(object.spanId, message.spanId = $util.newBuffer($util.base64.length(object.spanId)), 0);
                        else if (object.spanId.length >= 0)
                            message.spanId = object.spanId;
                if (object.traceState != null)
                    if (typeof object.traceState !== "string" || object.traceState.length)
                        message.traceState = $String(object.traceState);
                if (object.attributes) {
                    if (!$Array.isArray(object.attributes))
                        throw $TypeError(".otlp.Span.Link.attributes: array expected");
                    message.attributes = $Array(object.attributes.length);
                    for (let i = 0; i < object.attributes.length; ++i) {
                        if (!$util.isObject(object.attributes[i]))
                            throw $TypeError(".otlp.Span.Link.attributes: object expected");
                        message.attributes[i] = $root.otlp.KeyValue.fromObject(object.attributes[i], _depth + 1);
                    }
                }
                if (object.droppedAttributesCount != null)
                    if ($Number(object.droppedAttributesCount) !== 0)
                        message.droppedAttributesCount = object.droppedAttributesCount >>> 0;
                if (object.flags != null)
                    if ($Number(object.flags) !== 0)
                        message.flags = object.flags >>> 0;
                return message;
            };

            /**
             * Creates a plain object from a Link message. Also converts values to other types if specified.
             * @function toObject
             * @memberof otlp.Span.Link
             * @static
             * @param {otlp.Span.Link} message Link
             * @param {$protobuf.IConversionOptions} [options] Conversion options
             * @returns {Object.<string,*>} Plain object
             */
            Link.toObject = function (message, options, _depth) {
                if (!options)
                    options = {};
                if (_depth === $undefined)
                    _depth = 0;
                if (_depth > $util.recursionLimit)
                    throw $Error("max depth exceeded");
                let object = {};
                if (options.arrays || options.defaults)
                    object.attributes = [];
                if (options.defaults) {
                    if (options.bytes === $String)
                        object.traceId = "";
                    else {
                        object.traceId = [];
                        if (options.bytes !== $Array)
                            object.traceId = $util.newBuffer(object.traceId);
                    }
                    if (options.bytes === $String)
                        object.spanId = "";
                    else {
                        object.spanId = [];
                        if (options.bytes !== $Array)
                            object.spanId = $util.newBuffer(object.spanId);
                    }
                    object.traceState = "";
                    object.droppedAttributesCount = 0;
                    object.flags = 0;
                }
                if (message.traceId != null && $Object.hasOwnProperty.call(message, "traceId"))
                    object.traceId = options.bytes === $String ? $util.base64.encode(message.traceId, 0, message.traceId.length) : options.bytes === $Array ? $Array.prototype.slice.call(message.traceId) : message.traceId;
                if (message.spanId != null && $Object.hasOwnProperty.call(message, "spanId"))
                    object.spanId = options.bytes === $String ? $util.base64.encode(message.spanId, 0, message.spanId.length) : options.bytes === $Array ? $Array.prototype.slice.call(message.spanId) : message.spanId;
                if (message.traceState != null && $Object.hasOwnProperty.call(message, "traceState"))
                    object.traceState = message.traceState;
                if (message.attributes && message.attributes.length) {
                    object.attributes = $Array(message.attributes.length);
                    for (let j = 0; j < message.attributes.length; ++j)
                        object.attributes[j] = $root.otlp.KeyValue.toObject(message.attributes[j], options, _depth + 1);
                }
                if (message.droppedAttributesCount != null && $Object.hasOwnProperty.call(message, "droppedAttributesCount"))
                    object.droppedAttributesCount = message.droppedAttributesCount;
                if (message.flags != null && $Object.hasOwnProperty.call(message, "flags"))
                    object.flags = message.flags;
                return object;
            };

            /**
             * Converts this Link to JSON.
             * @function toJSON
             * @memberof otlp.Span.Link
             * @instance
             * @returns {Object.<string,*>} JSON object
             */
            Link.prototype.toJSON = function() {
                return Link.toObject(this, $protobuf.util.toJSONOptions);
            };

            /**
             * Gets the type url for Link
             * @function getTypeUrl
             * @memberof otlp.Span.Link
             * @static
             * @param {string} [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
             * @returns {string} The type url
             */
            Link.getTypeUrl = function(prefix) {
                if (prefix === $undefined)
                    prefix = "type.googleapis.com";
                return prefix + "/otlp.Span.Link";
            };

            return Link;
        })();

        return Span;
    })();

    otlp.Status = (function() {

        /**
         * Properties of a Status.
         * @typedef {Object} otlp.Status.$Properties
         * @property {string|null} [message] Status message
         * @property {number|null} [code] Status code
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */

        /**
         * Properties of a Status.
         * @memberof otlp
         * @interface IStatus
         * @augments otlp.Status.$Properties
         * @deprecated Use otlp.Status.$Properties instead.
         */

        /**
         * Shape of a Status.
         * @typedef {otlp.Status.$Properties} otlp.Status.$Shape
         */

        /**
         * Constructs a new Status.
         * @memberof otlp
         * @classdesc Represents a Status.
         * @constructor
         * @param {otlp.Status.$Properties=} [properties] Properties to set
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */
        const Status = function (properties) {
            if (properties)
                for (let keys = $Object.keys(properties), i = 0; i < keys.length; ++i)
                    if (properties[keys[i]] != null && keys[i] !== "__proto__")
                        this[keys[i]] = properties[keys[i]];
        };

        /**
         * Status message.
         * @member {string} message
         * @memberof otlp.Status
         * @instance
         */
        Status.prototype.message = "";

        /**
         * Status code.
         * @member {number} code
         * @memberof otlp.Status
         * @instance
         */
        Status.prototype.code = 0;

        /**
         * Encodes the specified Status message. Does not implicitly {@link otlp.Status.verify|verify} messages.
         * @function encode
         * @memberof otlp.Status
         * @static
         * @param {otlp.Status.$Properties} message Status message or plain object to encode
         * @param {$protobuf.Writer} [writer] Writer to encode to
         * @returns {$protobuf.Writer} Writer
         */
        Status.encode = function (message, writer, _depth) {
            if (!writer)
                writer = $Writer.create();
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            if (message.message != null && $Object.hasOwnProperty.call(message, "message") && message.message !== "")
                writer.uint32(/* id 2, wireType 2 =*/18).string(message.message);
            if (message.code != null && $Object.hasOwnProperty.call(message, "code") && message.code !== 0)
                writer.uint32(/* id 3, wireType 0 =*/24).int32(message.code);
            if (message.$unknowns != null && $Object.hasOwnProperty.call(message, "$unknowns"))
                for (let i = 0; i < message.$unknowns.length; ++i)
                    writer.raw(message.$unknowns[i]);
            return writer;
        };

        /**
         * Decodes a Status message from the specified reader or buffer.
         * @function decode
         * @memberof otlp.Status
         * @static
         * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
         * @param {number} [length] Message length if known beforehand
         * @returns {otlp.Status & otlp.Status.$Shape} Status
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        Status.decode = function (reader, length, _end, _depth, _target) {
            if (!(reader instanceof $Reader))
                reader = $Reader.create(reader);
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $Reader.recursionLimit)
                throw $Error("max depth exceeded");
            let end, message, value;
            if (length === $undefined)
                end = reader.len;
            else {
                end = reader.pos + length;
                if (end > reader.len)
                    throw $RangeError("index out of range");
                length = reader.len;
                reader.len = end;
            }
            message = _target || new $root.otlp.Status();
            while (reader.pos < end) {
                let start = reader.pos;
                let tag = reader.tag();
                if (tag === _end) {
                    _end = $undefined;
                    break;
                }
                let wireType = tag & 7;
                switch (tag >>>= 3) {
                case 2: {
                        if (wireType !== 2)
                            break;
                        if ((value = reader.stringVerify()).length)
                            message.message = value;
                        else
                            delete message.message;
                        continue;
                    }
                case 3: {
                        if (wireType !== 0)
                            break;
                        if (value = reader.int32())
                            message.code = value;
                        else
                            delete message.code;
                        continue;
                    }
                }
                reader.skipType(wireType, _depth, tag);
                if (!reader.discardUnknown) {
                    $util.makeProp(message, "$unknowns", false);
                    (message.$unknowns || (message.$unknowns = [])).push(reader.raw(start, reader.pos));
                }
            }
            if (length !== $undefined) {
                if (reader.pos !== end)
                    throw $RangeError("index out of range");
                reader.len = length;
            }
            if (_end !== $undefined)
                throw $Error("missing end group");
            return message;
        };

        /**
         * Creates a Status message from a plain object. Also converts values to their respective internal types.
         * @function fromObject
         * @memberof otlp.Status
         * @static
         * @param {Object.<string,*>} object Plain object
         * @returns {otlp.Status} Status
         */
        Status.fromObject = function (object, _depth) {
            if (object instanceof $root.otlp.Status)
                return object;
            if (!$util.isObject(object))
                throw $TypeError(".otlp.Status: object expected");
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let message = new $root.otlp.Status();
            if (object.message != null)
                if (typeof object.message !== "string" || object.message.length)
                    message.message = $String(object.message);
            if (object.code != null)
                if ($Number(object.code) !== 0)
                    message.code = object.code | 0;
            return message;
        };

        /**
         * Creates a plain object from a Status message. Also converts values to other types if specified.
         * @function toObject
         * @memberof otlp.Status
         * @static
         * @param {otlp.Status} message Status
         * @param {$protobuf.IConversionOptions} [options] Conversion options
         * @returns {Object.<string,*>} Plain object
         */
        Status.toObject = function (message, options, _depth) {
            if (!options)
                options = {};
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let object = {};
            if (options.defaults) {
                object.message = "";
                object.code = 0;
            }
            if (message.message != null && $Object.hasOwnProperty.call(message, "message"))
                object.message = message.message;
            if (message.code != null && $Object.hasOwnProperty.call(message, "code"))
                object.code = message.code;
            return object;
        };

        /**
         * Converts this Status to JSON.
         * @function toJSON
         * @memberof otlp.Status
         * @instance
         * @returns {Object.<string,*>} JSON object
         */
        Status.prototype.toJSON = function() {
            return Status.toObject(this, $protobuf.util.toJSONOptions);
        };

        /**
         * Gets the type url for Status
         * @function getTypeUrl
         * @memberof otlp.Status
         * @static
         * @param {string} [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns {string} The type url
         */
        Status.getTypeUrl = function(prefix) {
            if (prefix === $undefined)
                prefix = "type.googleapis.com";
            return prefix + "/otlp.Status";
        };

        return Status;
    })();

    otlp.RpcStatus = (function() {

        /**
         * Properties of a RpcStatus.
         * @typedef {Object} otlp.RpcStatus.$Properties
         * @property {number|null} [code] RpcStatus code
         * @property {string|null} [message] RpcStatus message
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */

        /**
         * Properties of a RpcStatus.
         * @memberof otlp
         * @interface IRpcStatus
         * @augments otlp.RpcStatus.$Properties
         * @deprecated Use otlp.RpcStatus.$Properties instead.
         */

        /**
         * Shape of a RpcStatus.
         * @typedef {otlp.RpcStatus.$Properties} otlp.RpcStatus.$Shape
         */

        /**
         * Constructs a new RpcStatus.
         * @memberof otlp
         * @classdesc Represents a RpcStatus.
         * @constructor
         * @param {otlp.RpcStatus.$Properties=} [properties] Properties to set
         * @property {Array.<Uint8Array>} [$unknowns] Unknown fields preserved while decoding when enabled
         */
        const RpcStatus = function (properties) {
            if (properties)
                for (let keys = $Object.keys(properties), i = 0; i < keys.length; ++i)
                    if (properties[keys[i]] != null && keys[i] !== "__proto__")
                        this[keys[i]] = properties[keys[i]];
        };

        /**
         * RpcStatus code.
         * @member {number} code
         * @memberof otlp.RpcStatus
         * @instance
         */
        RpcStatus.prototype.code = 0;

        /**
         * RpcStatus message.
         * @member {string} message
         * @memberof otlp.RpcStatus
         * @instance
         */
        RpcStatus.prototype.message = "";

        /**
         * Encodes the specified RpcStatus message. Does not implicitly {@link otlp.RpcStatus.verify|verify} messages.
         * @function encode
         * @memberof otlp.RpcStatus
         * @static
         * @param {otlp.RpcStatus.$Properties} message RpcStatus message or plain object to encode
         * @param {$protobuf.Writer} [writer] Writer to encode to
         * @returns {$protobuf.Writer} Writer
         */
        RpcStatus.encode = function (message, writer, _depth) {
            if (!writer)
                writer = $Writer.create();
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            if (message.code != null && $Object.hasOwnProperty.call(message, "code") && message.code !== 0)
                writer.uint32(/* id 1, wireType 0 =*/8).int32(message.code);
            if (message.message != null && $Object.hasOwnProperty.call(message, "message") && message.message !== "")
                writer.uint32(/* id 2, wireType 2 =*/18).string(message.message);
            if (message.$unknowns != null && $Object.hasOwnProperty.call(message, "$unknowns"))
                for (let i = 0; i < message.$unknowns.length; ++i)
                    writer.raw(message.$unknowns[i]);
            return writer;
        };

        /**
         * Decodes a RpcStatus message from the specified reader or buffer.
         * @function decode
         * @memberof otlp.RpcStatus
         * @static
         * @param {$protobuf.Reader|Uint8Array} reader Reader or buffer to decode from
         * @param {number} [length] Message length if known beforehand
         * @returns {otlp.RpcStatus & otlp.RpcStatus.$Shape} RpcStatus
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        RpcStatus.decode = function (reader, length, _end, _depth, _target) {
            if (!(reader instanceof $Reader))
                reader = $Reader.create(reader);
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $Reader.recursionLimit)
                throw $Error("max depth exceeded");
            let end, message, value;
            if (length === $undefined)
                end = reader.len;
            else {
                end = reader.pos + length;
                if (end > reader.len)
                    throw $RangeError("index out of range");
                length = reader.len;
                reader.len = end;
            }
            message = _target || new $root.otlp.RpcStatus();
            while (reader.pos < end) {
                let start = reader.pos;
                let tag = reader.tag();
                if (tag === _end) {
                    _end = $undefined;
                    break;
                }
                let wireType = tag & 7;
                switch (tag >>>= 3) {
                case 1: {
                        if (wireType !== 0)
                            break;
                        if (value = reader.int32())
                            message.code = value;
                        else
                            delete message.code;
                        continue;
                    }
                case 2: {
                        if (wireType !== 2)
                            break;
                        if ((value = reader.stringVerify()).length)
                            message.message = value;
                        else
                            delete message.message;
                        continue;
                    }
                }
                reader.skipType(wireType, _depth, tag);
                if (!reader.discardUnknown) {
                    $util.makeProp(message, "$unknowns", false);
                    (message.$unknowns || (message.$unknowns = [])).push(reader.raw(start, reader.pos));
                }
            }
            if (length !== $undefined) {
                if (reader.pos !== end)
                    throw $RangeError("index out of range");
                reader.len = length;
            }
            if (_end !== $undefined)
                throw $Error("missing end group");
            return message;
        };

        /**
         * Creates a RpcStatus message from a plain object. Also converts values to their respective internal types.
         * @function fromObject
         * @memberof otlp.RpcStatus
         * @static
         * @param {Object.<string,*>} object Plain object
         * @returns {otlp.RpcStatus} RpcStatus
         */
        RpcStatus.fromObject = function (object, _depth) {
            if (object instanceof $root.otlp.RpcStatus)
                return object;
            if (!$util.isObject(object))
                throw $TypeError(".otlp.RpcStatus: object expected");
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let message = new $root.otlp.RpcStatus();
            if (object.code != null)
                if ($Number(object.code) !== 0)
                    message.code = object.code | 0;
            if (object.message != null)
                if (typeof object.message !== "string" || object.message.length)
                    message.message = $String(object.message);
            return message;
        };

        /**
         * Creates a plain object from a RpcStatus message. Also converts values to other types if specified.
         * @function toObject
         * @memberof otlp.RpcStatus
         * @static
         * @param {otlp.RpcStatus} message RpcStatus
         * @param {$protobuf.IConversionOptions} [options] Conversion options
         * @returns {Object.<string,*>} Plain object
         */
        RpcStatus.toObject = function (message, options, _depth) {
            if (!options)
                options = {};
            if (_depth === $undefined)
                _depth = 0;
            if (_depth > $util.recursionLimit)
                throw $Error("max depth exceeded");
            let object = {};
            if (options.defaults) {
                object.code = 0;
                object.message = "";
            }
            if (message.code != null && $Object.hasOwnProperty.call(message, "code"))
                object.code = message.code;
            if (message.message != null && $Object.hasOwnProperty.call(message, "message"))
                object.message = message.message;
            return object;
        };

        /**
         * Converts this RpcStatus to JSON.
         * @function toJSON
         * @memberof otlp.RpcStatus
         * @instance
         * @returns {Object.<string,*>} JSON object
         */
        RpcStatus.prototype.toJSON = function() {
            return RpcStatus.toObject(this, $protobuf.util.toJSONOptions);
        };

        /**
         * Gets the type url for RpcStatus
         * @function getTypeUrl
         * @memberof otlp.RpcStatus
         * @static
         * @param {string} [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns {string} The type url
         */
        RpcStatus.getTypeUrl = function(prefix) {
            if (prefix === $undefined)
                prefix = "type.googleapis.com";
            return prefix + "/otlp.RpcStatus";
        };

        return RpcStatus;
    })();

    return otlp;
})();

export {
  $root as default
};
