import * as $protobuf from "protobufjs";
import Long = require("long");

/** Namespace otlp. */
export namespace otlp {

    /**
     * Properties of an AnyValue.
     * @deprecated Use otlp.AnyValue.$Properties instead.
     */
    interface IAnyValue extends otlp.AnyValue.$Properties {
    }

    /** Represents an AnyValue. */
    class AnyValue {

        /**
         * Constructs a new AnyValue.
         * @param [properties] Properties to set
         */
        constructor(properties?: otlp.AnyValue.$Properties);

        /** Unknown fields preserved while decoding when enabled */
        $unknowns?: Uint8Array[];

        /** AnyValue stringValue. */
        stringValue?: (string|null);

        /** AnyValue boolValue. */
        boolValue?: (boolean|null);

        /** AnyValue intValue. */
        intValue?: (number|Long|null);

        /** AnyValue doubleValue. */
        doubleValue?: (number|null);

        /** AnyValue arrayValue. */
        arrayValue?: (otlp.ArrayValue.$Properties|null);

        /** AnyValue kvlistValue. */
        kvlistValue?: (otlp.KeyValueList.$Properties|null);

        /** AnyValue bytesValue. */
        bytesValue?: (Uint8Array|null);

        /** AnyValue value. */
        value?: ("stringValue"|"boolValue"|"intValue"|"doubleValue"|"arrayValue"|"kvlistValue"|"bytesValue");

        /**
         * Encodes the specified AnyValue message. Does not implicitly {@link otlp.AnyValue.verify|verify} messages.
         * @param message AnyValue message or plain object to encode
         * @param [writer] Writer to encode to
         * @returns Writer
         */
        static encode(message: otlp.AnyValue.$Properties, writer?: $protobuf.Writer): $protobuf.Writer;

        /**
         * Decodes an AnyValue message from the specified reader or buffer.
         * @param reader Reader or buffer to decode from
         * @param [length] Message length if known beforehand
         * @returns {otlp.AnyValue & otlp.AnyValue.$Shape} AnyValue
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): otlp.AnyValue & otlp.AnyValue.$Shape;

        /**
         * Creates an AnyValue message from a plain object. Also converts values to their respective internal types.
         * @param object Plain object
         * @returns AnyValue
         */
        static fromObject(object: { [k: string]: any }): otlp.AnyValue;

        /**
         * Creates a plain object from an AnyValue message. Also converts values to other types if specified.
         * @param message AnyValue
         * @param [options] Conversion options
         * @returns Plain object
         */
        static toObject(message: otlp.AnyValue, options?: $protobuf.IConversionOptions): { [k: string]: any };

        /**
         * Converts this AnyValue to JSON.
         * @returns JSON object
         */
        toJSON(): { [k: string]: any };

        /**
         * Gets the type url for AnyValue
         * @param [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns The type url
         */
        static getTypeUrl(prefix?: string): string;
    }

    namespace AnyValue {

        /** Properties of an AnyValue. */
        interface $Properties {

            /** AnyValue stringValue */
            stringValue?: (string|null);

            /** AnyValue boolValue */
            boolValue?: (boolean|null);

            /** AnyValue intValue */
            intValue?: (number|Long|null);

            /** AnyValue doubleValue */
            doubleValue?: (number|null);

            /** AnyValue arrayValue */
            arrayValue?: (otlp.ArrayValue.$Properties|null);

            /** AnyValue kvlistValue */
            kvlistValue?: (otlp.KeyValueList.$Properties|null);

            /** AnyValue bytesValue */
            bytesValue?: (Uint8Array|null);

            /** AnyValue value */
            value?: ("stringValue"|"boolValue"|"intValue"|"doubleValue"|"arrayValue"|"kvlistValue"|"bytesValue");

            /** Unknown fields preserved while decoding when enabled */
            $unknowns?: Uint8Array[];
        }

        /** Narrowed shape of an AnyValue. */
        type $Shape = {
          stringValue?: string|null;
          boolValue?: boolean|null;
          intValue?: number|Long|null;
          doubleValue?: number|null;
          arrayValue?: otlp.ArrayValue.$Shape|null;
          kvlistValue?: otlp.KeyValueList.$Shape|null;
          bytesValue?: Uint8Array|null;
          $unknowns?: Uint8Array[];
        } & (
          ({ value?: undefined; stringValue?: null; boolValue?: null; intValue?: null; doubleValue?: null; arrayValue?: null; kvlistValue?: null; bytesValue?: null }|{ value?: "stringValue"; stringValue: string; boolValue?: null; intValue?: null; doubleValue?: null; arrayValue?: null; kvlistValue?: null; bytesValue?: null }|{ value?: "boolValue"; stringValue?: null; boolValue: boolean; intValue?: null; doubleValue?: null; arrayValue?: null; kvlistValue?: null; bytesValue?: null }|{ value?: "intValue"; stringValue?: null; boolValue?: null; intValue: number|Long; doubleValue?: null; arrayValue?: null; kvlistValue?: null; bytesValue?: null }|{ value?: "doubleValue"; stringValue?: null; boolValue?: null; intValue?: null; doubleValue: number; arrayValue?: null; kvlistValue?: null; bytesValue?: null }|{ value?: "arrayValue"; stringValue?: null; boolValue?: null; intValue?: null; doubleValue?: null; arrayValue: otlp.ArrayValue.$Shape; kvlistValue?: null; bytesValue?: null }|{ value?: "kvlistValue"; stringValue?: null; boolValue?: null; intValue?: null; doubleValue?: null; arrayValue?: null; kvlistValue: otlp.KeyValueList.$Shape; bytesValue?: null }|{ value?: "bytesValue"; stringValue?: null; boolValue?: null; intValue?: null; doubleValue?: null; arrayValue?: null; kvlistValue?: null; bytesValue: Uint8Array })
        );
    }

    /**
     * Properties of an ArrayValue.
     * @deprecated Use otlp.ArrayValue.$Properties instead.
     */
    interface IArrayValue extends otlp.ArrayValue.$Properties {
    }

    /** Represents an ArrayValue. */
    class ArrayValue {

        /**
         * Constructs a new ArrayValue.
         * @param [properties] Properties to set
         */
        constructor(properties?: otlp.ArrayValue.$Properties);

        /** Unknown fields preserved while decoding when enabled */
        $unknowns?: Uint8Array[];

        /** ArrayValue values. */
        values: otlp.AnyValue.$Properties[];

        /**
         * Encodes the specified ArrayValue message. Does not implicitly {@link otlp.ArrayValue.verify|verify} messages.
         * @param message ArrayValue message or plain object to encode
         * @param [writer] Writer to encode to
         * @returns Writer
         */
        static encode(message: otlp.ArrayValue.$Properties, writer?: $protobuf.Writer): $protobuf.Writer;

        /**
         * Decodes an ArrayValue message from the specified reader or buffer.
         * @param reader Reader or buffer to decode from
         * @param [length] Message length if known beforehand
         * @returns {otlp.ArrayValue & otlp.ArrayValue.$Shape} ArrayValue
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): otlp.ArrayValue & otlp.ArrayValue.$Shape;

        /**
         * Creates an ArrayValue message from a plain object. Also converts values to their respective internal types.
         * @param object Plain object
         * @returns ArrayValue
         */
        static fromObject(object: { [k: string]: any }): otlp.ArrayValue;

        /**
         * Creates a plain object from an ArrayValue message. Also converts values to other types if specified.
         * @param message ArrayValue
         * @param [options] Conversion options
         * @returns Plain object
         */
        static toObject(message: otlp.ArrayValue, options?: $protobuf.IConversionOptions): { [k: string]: any };

        /**
         * Converts this ArrayValue to JSON.
         * @returns JSON object
         */
        toJSON(): { [k: string]: any };

        /**
         * Gets the type url for ArrayValue
         * @param [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns The type url
         */
        static getTypeUrl(prefix?: string): string;
    }

    namespace ArrayValue {

        /** Properties of an ArrayValue. */
        interface $Properties {

            /** ArrayValue values */
            values?: (otlp.AnyValue.$Properties[]|null);

            /** Unknown fields preserved while decoding when enabled */
            $unknowns?: Uint8Array[];
        }

        /** Shape of an ArrayValue. */
        type $Shape = {
          values?: otlp.AnyValue.$Shape[]|null;
          $unknowns?: Uint8Array[];
        };
    }

    /**
     * Properties of a KeyValueList.
     * @deprecated Use otlp.KeyValueList.$Properties instead.
     */
    interface IKeyValueList extends otlp.KeyValueList.$Properties {
    }

    /** Represents a KeyValueList. */
    class KeyValueList {

        /**
         * Constructs a new KeyValueList.
         * @param [properties] Properties to set
         */
        constructor(properties?: otlp.KeyValueList.$Properties);

        /** Unknown fields preserved while decoding when enabled */
        $unknowns?: Uint8Array[];

        /** KeyValueList values. */
        values: otlp.KeyValue.$Properties[];

        /**
         * Encodes the specified KeyValueList message. Does not implicitly {@link otlp.KeyValueList.verify|verify} messages.
         * @param message KeyValueList message or plain object to encode
         * @param [writer] Writer to encode to
         * @returns Writer
         */
        static encode(message: otlp.KeyValueList.$Properties, writer?: $protobuf.Writer): $protobuf.Writer;

        /**
         * Decodes a KeyValueList message from the specified reader or buffer.
         * @param reader Reader or buffer to decode from
         * @param [length] Message length if known beforehand
         * @returns {otlp.KeyValueList & otlp.KeyValueList.$Shape} KeyValueList
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): otlp.KeyValueList & otlp.KeyValueList.$Shape;

        /**
         * Creates a KeyValueList message from a plain object. Also converts values to their respective internal types.
         * @param object Plain object
         * @returns KeyValueList
         */
        static fromObject(object: { [k: string]: any }): otlp.KeyValueList;

        /**
         * Creates a plain object from a KeyValueList message. Also converts values to other types if specified.
         * @param message KeyValueList
         * @param [options] Conversion options
         * @returns Plain object
         */
        static toObject(message: otlp.KeyValueList, options?: $protobuf.IConversionOptions): { [k: string]: any };

        /**
         * Converts this KeyValueList to JSON.
         * @returns JSON object
         */
        toJSON(): { [k: string]: any };

        /**
         * Gets the type url for KeyValueList
         * @param [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns The type url
         */
        static getTypeUrl(prefix?: string): string;
    }

    namespace KeyValueList {

        /** Properties of a KeyValueList. */
        interface $Properties {

            /** KeyValueList values */
            values?: (otlp.KeyValue.$Properties[]|null);

            /** Unknown fields preserved while decoding when enabled */
            $unknowns?: Uint8Array[];
        }

        /** Shape of a KeyValueList. */
        type $Shape = {
          values?: otlp.KeyValue.$Shape[]|null;
          $unknowns?: Uint8Array[];
        };
    }

    /**
     * Properties of a KeyValue.
     * @deprecated Use otlp.KeyValue.$Properties instead.
     */
    interface IKeyValue extends otlp.KeyValue.$Properties {
    }

    /** Represents a KeyValue. */
    class KeyValue {

        /**
         * Constructs a new KeyValue.
         * @param [properties] Properties to set
         */
        constructor(properties?: otlp.KeyValue.$Properties);

        /** Unknown fields preserved while decoding when enabled */
        $unknowns?: Uint8Array[];

        /** KeyValue key. */
        key: string;

        /** KeyValue value. */
        value?: (otlp.AnyValue.$Properties|null);

        /**
         * Encodes the specified KeyValue message. Does not implicitly {@link otlp.KeyValue.verify|verify} messages.
         * @param message KeyValue message or plain object to encode
         * @param [writer] Writer to encode to
         * @returns Writer
         */
        static encode(message: otlp.KeyValue.$Properties, writer?: $protobuf.Writer): $protobuf.Writer;

        /**
         * Decodes a KeyValue message from the specified reader or buffer.
         * @param reader Reader or buffer to decode from
         * @param [length] Message length if known beforehand
         * @returns {otlp.KeyValue & otlp.KeyValue.$Shape} KeyValue
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): otlp.KeyValue & otlp.KeyValue.$Shape;

        /**
         * Creates a KeyValue message from a plain object. Also converts values to their respective internal types.
         * @param object Plain object
         * @returns KeyValue
         */
        static fromObject(object: { [k: string]: any }): otlp.KeyValue;

        /**
         * Creates a plain object from a KeyValue message. Also converts values to other types if specified.
         * @param message KeyValue
         * @param [options] Conversion options
         * @returns Plain object
         */
        static toObject(message: otlp.KeyValue, options?: $protobuf.IConversionOptions): { [k: string]: any };

        /**
         * Converts this KeyValue to JSON.
         * @returns JSON object
         */
        toJSON(): { [k: string]: any };

        /**
         * Gets the type url for KeyValue
         * @param [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns The type url
         */
        static getTypeUrl(prefix?: string): string;
    }

    namespace KeyValue {

        /** Properties of a KeyValue. */
        interface $Properties {

            /** KeyValue key */
            key?: (string|null);

            /** KeyValue value */
            value?: (otlp.AnyValue.$Properties|null);

            /** Unknown fields preserved while decoding when enabled */
            $unknowns?: Uint8Array[];
        }

        /** Shape of a KeyValue. */
        type $Shape = {
          key?: string|null;
          value?: otlp.AnyValue.$Shape|null;
          $unknowns?: Uint8Array[];
        };
    }

    /**
     * Properties of an InstrumentationScope.
     * @deprecated Use otlp.InstrumentationScope.$Properties instead.
     */
    interface IInstrumentationScope extends otlp.InstrumentationScope.$Properties {
    }

    /** Represents an InstrumentationScope. */
    class InstrumentationScope {

        /**
         * Constructs a new InstrumentationScope.
         * @param [properties] Properties to set
         */
        constructor(properties?: otlp.InstrumentationScope.$Properties);

        /** Unknown fields preserved while decoding when enabled */
        $unknowns?: Uint8Array[];

        /** InstrumentationScope name. */
        name: string;

        /** InstrumentationScope version. */
        version: string;

        /** InstrumentationScope attributes. */
        attributes: otlp.KeyValue.$Properties[];

        /** InstrumentationScope droppedAttributesCount. */
        droppedAttributesCount: number;

        /**
         * Encodes the specified InstrumentationScope message. Does not implicitly {@link otlp.InstrumentationScope.verify|verify} messages.
         * @param message InstrumentationScope message or plain object to encode
         * @param [writer] Writer to encode to
         * @returns Writer
         */
        static encode(message: otlp.InstrumentationScope.$Properties, writer?: $protobuf.Writer): $protobuf.Writer;

        /**
         * Decodes an InstrumentationScope message from the specified reader or buffer.
         * @param reader Reader or buffer to decode from
         * @param [length] Message length if known beforehand
         * @returns {otlp.InstrumentationScope & otlp.InstrumentationScope.$Shape} InstrumentationScope
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): otlp.InstrumentationScope & otlp.InstrumentationScope.$Shape;

        /**
         * Creates an InstrumentationScope message from a plain object. Also converts values to their respective internal types.
         * @param object Plain object
         * @returns InstrumentationScope
         */
        static fromObject(object: { [k: string]: any }): otlp.InstrumentationScope;

        /**
         * Creates a plain object from an InstrumentationScope message. Also converts values to other types if specified.
         * @param message InstrumentationScope
         * @param [options] Conversion options
         * @returns Plain object
         */
        static toObject(message: otlp.InstrumentationScope, options?: $protobuf.IConversionOptions): { [k: string]: any };

        /**
         * Converts this InstrumentationScope to JSON.
         * @returns JSON object
         */
        toJSON(): { [k: string]: any };

        /**
         * Gets the type url for InstrumentationScope
         * @param [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns The type url
         */
        static getTypeUrl(prefix?: string): string;
    }

    namespace InstrumentationScope {

        /** Properties of an InstrumentationScope. */
        interface $Properties {

            /** InstrumentationScope name */
            name?: (string|null);

            /** InstrumentationScope version */
            version?: (string|null);

            /** InstrumentationScope attributes */
            attributes?: (otlp.KeyValue.$Properties[]|null);

            /** InstrumentationScope droppedAttributesCount */
            droppedAttributesCount?: (number|null);

            /** Unknown fields preserved while decoding when enabled */
            $unknowns?: Uint8Array[];
        }

        /** Shape of an InstrumentationScope. */
        type $Shape = {
          name?: string|null;
          version?: string|null;
          attributes?: otlp.KeyValue.$Shape[]|null;
          droppedAttributesCount?: number|null;
          $unknowns?: Uint8Array[];
        };
    }

    /**
     * Properties of a Resource.
     * @deprecated Use otlp.Resource.$Properties instead.
     */
    interface IResource extends otlp.Resource.$Properties {
    }

    /** Represents a Resource. */
    class Resource {

        /**
         * Constructs a new Resource.
         * @param [properties] Properties to set
         */
        constructor(properties?: otlp.Resource.$Properties);

        /** Unknown fields preserved while decoding when enabled */
        $unknowns?: Uint8Array[];

        /** Resource attributes. */
        attributes: otlp.KeyValue.$Properties[];

        /** Resource droppedAttributesCount. */
        droppedAttributesCount: number;

        /**
         * Encodes the specified Resource message. Does not implicitly {@link otlp.Resource.verify|verify} messages.
         * @param message Resource message or plain object to encode
         * @param [writer] Writer to encode to
         * @returns Writer
         */
        static encode(message: otlp.Resource.$Properties, writer?: $protobuf.Writer): $protobuf.Writer;

        /**
         * Decodes a Resource message from the specified reader or buffer.
         * @param reader Reader or buffer to decode from
         * @param [length] Message length if known beforehand
         * @returns {otlp.Resource & otlp.Resource.$Shape} Resource
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): otlp.Resource & otlp.Resource.$Shape;

        /**
         * Creates a Resource message from a plain object. Also converts values to their respective internal types.
         * @param object Plain object
         * @returns Resource
         */
        static fromObject(object: { [k: string]: any }): otlp.Resource;

        /**
         * Creates a plain object from a Resource message. Also converts values to other types if specified.
         * @param message Resource
         * @param [options] Conversion options
         * @returns Plain object
         */
        static toObject(message: otlp.Resource, options?: $protobuf.IConversionOptions): { [k: string]: any };

        /**
         * Converts this Resource to JSON.
         * @returns JSON object
         */
        toJSON(): { [k: string]: any };

        /**
         * Gets the type url for Resource
         * @param [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns The type url
         */
        static getTypeUrl(prefix?: string): string;
    }

    namespace Resource {

        /** Properties of a Resource. */
        interface $Properties {

            /** Resource attributes */
            attributes?: (otlp.KeyValue.$Properties[]|null);

            /** Resource droppedAttributesCount */
            droppedAttributesCount?: (number|null);

            /** Unknown fields preserved while decoding when enabled */
            $unknowns?: Uint8Array[];
        }

        /** Shape of a Resource. */
        type $Shape = {
          attributes?: otlp.KeyValue.$Shape[]|null;
          droppedAttributesCount?: number|null;
          $unknowns?: Uint8Array[];
        };
    }

    /**
     * Properties of an ExportTraceServiceRequest.
     * @deprecated Use otlp.ExportTraceServiceRequest.$Properties instead.
     */
    interface IExportTraceServiceRequest extends otlp.ExportTraceServiceRequest.$Properties {
    }

    /** Represents an ExportTraceServiceRequest. */
    class ExportTraceServiceRequest {

        /**
         * Constructs a new ExportTraceServiceRequest.
         * @param [properties] Properties to set
         */
        constructor(properties?: otlp.ExportTraceServiceRequest.$Properties);

        /** Unknown fields preserved while decoding when enabled */
        $unknowns?: Uint8Array[];

        /** ExportTraceServiceRequest resourceSpans. */
        resourceSpans: otlp.ResourceSpans.$Properties[];

        /**
         * Encodes the specified ExportTraceServiceRequest message. Does not implicitly {@link otlp.ExportTraceServiceRequest.verify|verify} messages.
         * @param message ExportTraceServiceRequest message or plain object to encode
         * @param [writer] Writer to encode to
         * @returns Writer
         */
        static encode(message: otlp.ExportTraceServiceRequest.$Properties, writer?: $protobuf.Writer): $protobuf.Writer;

        /**
         * Decodes an ExportTraceServiceRequest message from the specified reader or buffer.
         * @param reader Reader or buffer to decode from
         * @param [length] Message length if known beforehand
         * @returns {otlp.ExportTraceServiceRequest & otlp.ExportTraceServiceRequest.$Shape} ExportTraceServiceRequest
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): otlp.ExportTraceServiceRequest & otlp.ExportTraceServiceRequest.$Shape;

        /**
         * Creates an ExportTraceServiceRequest message from a plain object. Also converts values to their respective internal types.
         * @param object Plain object
         * @returns ExportTraceServiceRequest
         */
        static fromObject(object: { [k: string]: any }): otlp.ExportTraceServiceRequest;

        /**
         * Creates a plain object from an ExportTraceServiceRequest message. Also converts values to other types if specified.
         * @param message ExportTraceServiceRequest
         * @param [options] Conversion options
         * @returns Plain object
         */
        static toObject(message: otlp.ExportTraceServiceRequest, options?: $protobuf.IConversionOptions): { [k: string]: any };

        /**
         * Converts this ExportTraceServiceRequest to JSON.
         * @returns JSON object
         */
        toJSON(): { [k: string]: any };

        /**
         * Gets the type url for ExportTraceServiceRequest
         * @param [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns The type url
         */
        static getTypeUrl(prefix?: string): string;
    }

    namespace ExportTraceServiceRequest {

        /** Properties of an ExportTraceServiceRequest. */
        interface $Properties {

            /** ExportTraceServiceRequest resourceSpans */
            resourceSpans?: (otlp.ResourceSpans.$Properties[]|null);

            /** Unknown fields preserved while decoding when enabled */
            $unknowns?: Uint8Array[];
        }

        /** Shape of an ExportTraceServiceRequest. */
        type $Shape = {
          resourceSpans?: otlp.ResourceSpans.$Shape[]|null;
          $unknowns?: Uint8Array[];
        };
    }

    /**
     * Properties of an ExportTraceServiceResponse.
     * @deprecated Use otlp.ExportTraceServiceResponse.$Properties instead.
     */
    interface IExportTraceServiceResponse extends otlp.ExportTraceServiceResponse.$Properties {
    }

    /** Represents an ExportTraceServiceResponse. */
    class ExportTraceServiceResponse {

        /**
         * Constructs a new ExportTraceServiceResponse.
         * @param [properties] Properties to set
         */
        constructor(properties?: otlp.ExportTraceServiceResponse.$Properties);

        /** Unknown fields preserved while decoding when enabled */
        $unknowns?: Uint8Array[];

        /** ExportTraceServiceResponse partialSuccess. */
        partialSuccess?: (otlp.ExportTracePartialSuccess.$Properties|null);

        /**
         * Encodes the specified ExportTraceServiceResponse message. Does not implicitly {@link otlp.ExportTraceServiceResponse.verify|verify} messages.
         * @param message ExportTraceServiceResponse message or plain object to encode
         * @param [writer] Writer to encode to
         * @returns Writer
         */
        static encode(message: otlp.ExportTraceServiceResponse.$Properties, writer?: $protobuf.Writer): $protobuf.Writer;

        /**
         * Decodes an ExportTraceServiceResponse message from the specified reader or buffer.
         * @param reader Reader or buffer to decode from
         * @param [length] Message length if known beforehand
         * @returns {otlp.ExportTraceServiceResponse & otlp.ExportTraceServiceResponse.$Shape} ExportTraceServiceResponse
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): otlp.ExportTraceServiceResponse & otlp.ExportTraceServiceResponse.$Shape;

        /**
         * Creates an ExportTraceServiceResponse message from a plain object. Also converts values to their respective internal types.
         * @param object Plain object
         * @returns ExportTraceServiceResponse
         */
        static fromObject(object: { [k: string]: any }): otlp.ExportTraceServiceResponse;

        /**
         * Creates a plain object from an ExportTraceServiceResponse message. Also converts values to other types if specified.
         * @param message ExportTraceServiceResponse
         * @param [options] Conversion options
         * @returns Plain object
         */
        static toObject(message: otlp.ExportTraceServiceResponse, options?: $protobuf.IConversionOptions): { [k: string]: any };

        /**
         * Converts this ExportTraceServiceResponse to JSON.
         * @returns JSON object
         */
        toJSON(): { [k: string]: any };

        /**
         * Gets the type url for ExportTraceServiceResponse
         * @param [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns The type url
         */
        static getTypeUrl(prefix?: string): string;
    }

    namespace ExportTraceServiceResponse {

        /** Properties of an ExportTraceServiceResponse. */
        interface $Properties {

            /** ExportTraceServiceResponse partialSuccess */
            partialSuccess?: (otlp.ExportTracePartialSuccess.$Properties|null);

            /** Unknown fields preserved while decoding when enabled */
            $unknowns?: Uint8Array[];
        }

        /** Shape of an ExportTraceServiceResponse. */
        type $Shape = otlp.ExportTraceServiceResponse.$Properties;
    }

    /**
     * Properties of an ExportTracePartialSuccess.
     * @deprecated Use otlp.ExportTracePartialSuccess.$Properties instead.
     */
    interface IExportTracePartialSuccess extends otlp.ExportTracePartialSuccess.$Properties {
    }

    /** Represents an ExportTracePartialSuccess. */
    class ExportTracePartialSuccess {

        /**
         * Constructs a new ExportTracePartialSuccess.
         * @param [properties] Properties to set
         */
        constructor(properties?: otlp.ExportTracePartialSuccess.$Properties);

        /** Unknown fields preserved while decoding when enabled */
        $unknowns?: Uint8Array[];

        /** ExportTracePartialSuccess rejectedSpans. */
        rejectedSpans: (number|Long);

        /** ExportTracePartialSuccess errorMessage. */
        errorMessage: string;

        /**
         * Encodes the specified ExportTracePartialSuccess message. Does not implicitly {@link otlp.ExportTracePartialSuccess.verify|verify} messages.
         * @param message ExportTracePartialSuccess message or plain object to encode
         * @param [writer] Writer to encode to
         * @returns Writer
         */
        static encode(message: otlp.ExportTracePartialSuccess.$Properties, writer?: $protobuf.Writer): $protobuf.Writer;

        /**
         * Decodes an ExportTracePartialSuccess message from the specified reader or buffer.
         * @param reader Reader or buffer to decode from
         * @param [length] Message length if known beforehand
         * @returns {otlp.ExportTracePartialSuccess & otlp.ExportTracePartialSuccess.$Shape} ExportTracePartialSuccess
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): otlp.ExportTracePartialSuccess & otlp.ExportTracePartialSuccess.$Shape;

        /**
         * Creates an ExportTracePartialSuccess message from a plain object. Also converts values to their respective internal types.
         * @param object Plain object
         * @returns ExportTracePartialSuccess
         */
        static fromObject(object: { [k: string]: any }): otlp.ExportTracePartialSuccess;

        /**
         * Creates a plain object from an ExportTracePartialSuccess message. Also converts values to other types if specified.
         * @param message ExportTracePartialSuccess
         * @param [options] Conversion options
         * @returns Plain object
         */
        static toObject(message: otlp.ExportTracePartialSuccess, options?: $protobuf.IConversionOptions): { [k: string]: any };

        /**
         * Converts this ExportTracePartialSuccess to JSON.
         * @returns JSON object
         */
        toJSON(): { [k: string]: any };

        /**
         * Gets the type url for ExportTracePartialSuccess
         * @param [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns The type url
         */
        static getTypeUrl(prefix?: string): string;
    }

    namespace ExportTracePartialSuccess {

        /** Properties of an ExportTracePartialSuccess. */
        interface $Properties {

            /** ExportTracePartialSuccess rejectedSpans */
            rejectedSpans?: (number|Long|null);

            /** ExportTracePartialSuccess errorMessage */
            errorMessage?: (string|null);

            /** Unknown fields preserved while decoding when enabled */
            $unknowns?: Uint8Array[];
        }

        /** Shape of an ExportTracePartialSuccess. */
        type $Shape = otlp.ExportTracePartialSuccess.$Properties;
    }

    /**
     * Properties of a ResourceSpans.
     * @deprecated Use otlp.ResourceSpans.$Properties instead.
     */
    interface IResourceSpans extends otlp.ResourceSpans.$Properties {
    }

    /** Represents a ResourceSpans. */
    class ResourceSpans {

        /**
         * Constructs a new ResourceSpans.
         * @param [properties] Properties to set
         */
        constructor(properties?: otlp.ResourceSpans.$Properties);

        /** Unknown fields preserved while decoding when enabled */
        $unknowns?: Uint8Array[];

        /** ResourceSpans resource. */
        resource?: (otlp.Resource.$Properties|null);

        /** ResourceSpans scopeSpans. */
        scopeSpans: otlp.ScopeSpans.$Properties[];

        /** ResourceSpans schemaUrl. */
        schemaUrl: string;

        /**
         * Encodes the specified ResourceSpans message. Does not implicitly {@link otlp.ResourceSpans.verify|verify} messages.
         * @param message ResourceSpans message or plain object to encode
         * @param [writer] Writer to encode to
         * @returns Writer
         */
        static encode(message: otlp.ResourceSpans.$Properties, writer?: $protobuf.Writer): $protobuf.Writer;

        /**
         * Decodes a ResourceSpans message from the specified reader or buffer.
         * @param reader Reader or buffer to decode from
         * @param [length] Message length if known beforehand
         * @returns {otlp.ResourceSpans & otlp.ResourceSpans.$Shape} ResourceSpans
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): otlp.ResourceSpans & otlp.ResourceSpans.$Shape;

        /**
         * Creates a ResourceSpans message from a plain object. Also converts values to their respective internal types.
         * @param object Plain object
         * @returns ResourceSpans
         */
        static fromObject(object: { [k: string]: any }): otlp.ResourceSpans;

        /**
         * Creates a plain object from a ResourceSpans message. Also converts values to other types if specified.
         * @param message ResourceSpans
         * @param [options] Conversion options
         * @returns Plain object
         */
        static toObject(message: otlp.ResourceSpans, options?: $protobuf.IConversionOptions): { [k: string]: any };

        /**
         * Converts this ResourceSpans to JSON.
         * @returns JSON object
         */
        toJSON(): { [k: string]: any };

        /**
         * Gets the type url for ResourceSpans
         * @param [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns The type url
         */
        static getTypeUrl(prefix?: string): string;
    }

    namespace ResourceSpans {

        /** Properties of a ResourceSpans. */
        interface $Properties {

            /** ResourceSpans resource */
            resource?: (otlp.Resource.$Properties|null);

            /** ResourceSpans scopeSpans */
            scopeSpans?: (otlp.ScopeSpans.$Properties[]|null);

            /** ResourceSpans schemaUrl */
            schemaUrl?: (string|null);

            /** Unknown fields preserved while decoding when enabled */
            $unknowns?: Uint8Array[];
        }

        /** Shape of a ResourceSpans. */
        type $Shape = {
          resource?: otlp.Resource.$Shape|null;
          scopeSpans?: otlp.ScopeSpans.$Shape[]|null;
          schemaUrl?: string|null;
          $unknowns?: Uint8Array[];
        };
    }

    /**
     * Properties of a ScopeSpans.
     * @deprecated Use otlp.ScopeSpans.$Properties instead.
     */
    interface IScopeSpans extends otlp.ScopeSpans.$Properties {
    }

    /** Represents a ScopeSpans. */
    class ScopeSpans {

        /**
         * Constructs a new ScopeSpans.
         * @param [properties] Properties to set
         */
        constructor(properties?: otlp.ScopeSpans.$Properties);

        /** Unknown fields preserved while decoding when enabled */
        $unknowns?: Uint8Array[];

        /** ScopeSpans scope. */
        scope?: (otlp.InstrumentationScope.$Properties|null);

        /** ScopeSpans spans. */
        spans: otlp.Span.$Properties[];

        /** ScopeSpans schemaUrl. */
        schemaUrl: string;

        /**
         * Encodes the specified ScopeSpans message. Does not implicitly {@link otlp.ScopeSpans.verify|verify} messages.
         * @param message ScopeSpans message or plain object to encode
         * @param [writer] Writer to encode to
         * @returns Writer
         */
        static encode(message: otlp.ScopeSpans.$Properties, writer?: $protobuf.Writer): $protobuf.Writer;

        /**
         * Decodes a ScopeSpans message from the specified reader or buffer.
         * @param reader Reader or buffer to decode from
         * @param [length] Message length if known beforehand
         * @returns {otlp.ScopeSpans & otlp.ScopeSpans.$Shape} ScopeSpans
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): otlp.ScopeSpans & otlp.ScopeSpans.$Shape;

        /**
         * Creates a ScopeSpans message from a plain object. Also converts values to their respective internal types.
         * @param object Plain object
         * @returns ScopeSpans
         */
        static fromObject(object: { [k: string]: any }): otlp.ScopeSpans;

        /**
         * Creates a plain object from a ScopeSpans message. Also converts values to other types if specified.
         * @param message ScopeSpans
         * @param [options] Conversion options
         * @returns Plain object
         */
        static toObject(message: otlp.ScopeSpans, options?: $protobuf.IConversionOptions): { [k: string]: any };

        /**
         * Converts this ScopeSpans to JSON.
         * @returns JSON object
         */
        toJSON(): { [k: string]: any };

        /**
         * Gets the type url for ScopeSpans
         * @param [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns The type url
         */
        static getTypeUrl(prefix?: string): string;
    }

    namespace ScopeSpans {

        /** Properties of a ScopeSpans. */
        interface $Properties {

            /** ScopeSpans scope */
            scope?: (otlp.InstrumentationScope.$Properties|null);

            /** ScopeSpans spans */
            spans?: (otlp.Span.$Properties[]|null);

            /** ScopeSpans schemaUrl */
            schemaUrl?: (string|null);

            /** Unknown fields preserved while decoding when enabled */
            $unknowns?: Uint8Array[];
        }

        /** Shape of a ScopeSpans. */
        type $Shape = {
          scope?: otlp.InstrumentationScope.$Shape|null;
          spans?: otlp.Span.$Shape[]|null;
          schemaUrl?: string|null;
          $unknowns?: Uint8Array[];
        };
    }

    /**
     * Properties of a Span.
     * @deprecated Use otlp.Span.$Properties instead.
     */
    interface ISpan extends otlp.Span.$Properties {
    }

    /** Represents a Span. */
    class Span {

        /**
         * Constructs a new Span.
         * @param [properties] Properties to set
         */
        constructor(properties?: otlp.Span.$Properties);

        /** Unknown fields preserved while decoding when enabled */
        $unknowns?: Uint8Array[];

        /** Span traceId. */
        traceId: Uint8Array;

        /** Span spanId. */
        spanId: Uint8Array;

        /** Span traceState. */
        traceState: string;

        /** Span parentSpanId. */
        parentSpanId: Uint8Array;

        /** Span flags. */
        flags: number;

        /** Span name. */
        name: string;

        /** Span kind. */
        kind: number;

        /** Span startTimeUnixNano. */
        startTimeUnixNano: (number|Long);

        /** Span endTimeUnixNano. */
        endTimeUnixNano: (number|Long);

        /** Span attributes. */
        attributes: otlp.KeyValue.$Properties[];

        /** Span droppedAttributesCount. */
        droppedAttributesCount: number;

        /** Span events. */
        events: otlp.Span.Event.$Properties[];

        /** Span droppedEventsCount. */
        droppedEventsCount: number;

        /** Span links. */
        links: otlp.Span.Link.$Properties[];

        /** Span droppedLinksCount. */
        droppedLinksCount: number;

        /** Span status. */
        status?: (otlp.Status.$Properties|null);

        /**
         * Encodes the specified Span message. Does not implicitly {@link otlp.Span.verify|verify} messages.
         * @param message Span message or plain object to encode
         * @param [writer] Writer to encode to
         * @returns Writer
         */
        static encode(message: otlp.Span.$Properties, writer?: $protobuf.Writer): $protobuf.Writer;

        /**
         * Decodes a Span message from the specified reader or buffer.
         * @param reader Reader or buffer to decode from
         * @param [length] Message length if known beforehand
         * @returns {otlp.Span & otlp.Span.$Shape} Span
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): otlp.Span & otlp.Span.$Shape;

        /**
         * Creates a Span message from a plain object. Also converts values to their respective internal types.
         * @param object Plain object
         * @returns Span
         */
        static fromObject(object: { [k: string]: any }): otlp.Span;

        /**
         * Creates a plain object from a Span message. Also converts values to other types if specified.
         * @param message Span
         * @param [options] Conversion options
         * @returns Plain object
         */
        static toObject(message: otlp.Span, options?: $protobuf.IConversionOptions): { [k: string]: any };

        /**
         * Converts this Span to JSON.
         * @returns JSON object
         */
        toJSON(): { [k: string]: any };

        /**
         * Gets the type url for Span
         * @param [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns The type url
         */
        static getTypeUrl(prefix?: string): string;
    }

    namespace Span {

        /** Properties of a Span. */
        interface $Properties {

            /** Span traceId */
            traceId?: (Uint8Array|null);

            /** Span spanId */
            spanId?: (Uint8Array|null);

            /** Span traceState */
            traceState?: (string|null);

            /** Span parentSpanId */
            parentSpanId?: (Uint8Array|null);

            /** Span flags */
            flags?: (number|null);

            /** Span name */
            name?: (string|null);

            /** Span kind */
            kind?: (number|null);

            /** Span startTimeUnixNano */
            startTimeUnixNano?: (number|Long|null);

            /** Span endTimeUnixNano */
            endTimeUnixNano?: (number|Long|null);

            /** Span attributes */
            attributes?: (otlp.KeyValue.$Properties[]|null);

            /** Span droppedAttributesCount */
            droppedAttributesCount?: (number|null);

            /** Span events */
            events?: (otlp.Span.Event.$Properties[]|null);

            /** Span droppedEventsCount */
            droppedEventsCount?: (number|null);

            /** Span links */
            links?: (otlp.Span.Link.$Properties[]|null);

            /** Span droppedLinksCount */
            droppedLinksCount?: (number|null);

            /** Span status */
            status?: (otlp.Status.$Properties|null);

            /** Unknown fields preserved while decoding when enabled */
            $unknowns?: Uint8Array[];
        }

        /** Shape of a Span. */
        type $Shape = {
          traceId?: Uint8Array|null;
          spanId?: Uint8Array|null;
          traceState?: string|null;
          parentSpanId?: Uint8Array|null;
          flags?: number|null;
          name?: string|null;
          kind?: number|null;
          startTimeUnixNano?: number|Long|null;
          endTimeUnixNano?: number|Long|null;
          attributes?: otlp.KeyValue.$Shape[]|null;
          droppedAttributesCount?: number|null;
          events?: otlp.Span.Event.$Shape[]|null;
          droppedEventsCount?: number|null;
          links?: otlp.Span.Link.$Shape[]|null;
          droppedLinksCount?: number|null;
          status?: otlp.Status.$Shape|null;
          $unknowns?: Uint8Array[];
        };

        /**
         * Properties of an Event.
         * @deprecated Use otlp.Span.Event.$Properties instead.
         */
        interface IEvent extends otlp.Span.Event.$Properties {
        }

        /** Represents an Event. */
        class Event {

            /**
             * Constructs a new Event.
             * @param [properties] Properties to set
             */
            constructor(properties?: otlp.Span.Event.$Properties);

            /** Unknown fields preserved while decoding when enabled */
            $unknowns?: Uint8Array[];

            /** Event timeUnixNano. */
            timeUnixNano: (number|Long);

            /** Event name. */
            name: string;

            /** Event attributes. */
            attributes: otlp.KeyValue.$Properties[];

            /** Event droppedAttributesCount. */
            droppedAttributesCount: number;

            /**
             * Encodes the specified Event message. Does not implicitly {@link otlp.Span.Event.verify|verify} messages.
             * @param message Event message or plain object to encode
             * @param [writer] Writer to encode to
             * @returns Writer
             */
            static encode(message: otlp.Span.Event.$Properties, writer?: $protobuf.Writer): $protobuf.Writer;

            /**
             * Decodes an Event message from the specified reader or buffer.
             * @param reader Reader or buffer to decode from
             * @param [length] Message length if known beforehand
             * @returns {otlp.Span.Event & otlp.Span.Event.$Shape} Event
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): otlp.Span.Event & otlp.Span.Event.$Shape;

            /**
             * Creates an Event message from a plain object. Also converts values to their respective internal types.
             * @param object Plain object
             * @returns Event
             */
            static fromObject(object: { [k: string]: any }): otlp.Span.Event;

            /**
             * Creates a plain object from an Event message. Also converts values to other types if specified.
             * @param message Event
             * @param [options] Conversion options
             * @returns Plain object
             */
            static toObject(message: otlp.Span.Event, options?: $protobuf.IConversionOptions): { [k: string]: any };

            /**
             * Converts this Event to JSON.
             * @returns JSON object
             */
            toJSON(): { [k: string]: any };

            /**
             * Gets the type url for Event
             * @param [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
             * @returns The type url
             */
            static getTypeUrl(prefix?: string): string;
        }

        namespace Event {

            /** Properties of an Event. */
            interface $Properties {

                /** Event timeUnixNano */
                timeUnixNano?: (number|Long|null);

                /** Event name */
                name?: (string|null);

                /** Event attributes */
                attributes?: (otlp.KeyValue.$Properties[]|null);

                /** Event droppedAttributesCount */
                droppedAttributesCount?: (number|null);

                /** Unknown fields preserved while decoding when enabled */
                $unknowns?: Uint8Array[];
            }

            /** Shape of an Event. */
            type $Shape = {
              timeUnixNano?: number|Long|null;
              name?: string|null;
              attributes?: otlp.KeyValue.$Shape[]|null;
              droppedAttributesCount?: number|null;
              $unknowns?: Uint8Array[];
            };
        }

        /**
         * Properties of a Link.
         * @deprecated Use otlp.Span.Link.$Properties instead.
         */
        interface ILink extends otlp.Span.Link.$Properties {
        }

        /** Represents a Link. */
        class Link {

            /**
             * Constructs a new Link.
             * @param [properties] Properties to set
             */
            constructor(properties?: otlp.Span.Link.$Properties);

            /** Unknown fields preserved while decoding when enabled */
            $unknowns?: Uint8Array[];

            /** Link traceId. */
            traceId: Uint8Array;

            /** Link spanId. */
            spanId: Uint8Array;

            /** Link traceState. */
            traceState: string;

            /** Link attributes. */
            attributes: otlp.KeyValue.$Properties[];

            /** Link droppedAttributesCount. */
            droppedAttributesCount: number;

            /** Link flags. */
            flags: number;

            /**
             * Encodes the specified Link message. Does not implicitly {@link otlp.Span.Link.verify|verify} messages.
             * @param message Link message or plain object to encode
             * @param [writer] Writer to encode to
             * @returns Writer
             */
            static encode(message: otlp.Span.Link.$Properties, writer?: $protobuf.Writer): $protobuf.Writer;

            /**
             * Decodes a Link message from the specified reader or buffer.
             * @param reader Reader or buffer to decode from
             * @param [length] Message length if known beforehand
             * @returns {otlp.Span.Link & otlp.Span.Link.$Shape} Link
             * @throws {Error} If the payload is not a reader or valid buffer
             * @throws {$protobuf.util.ProtocolError} If required fields are missing
             */
            static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): otlp.Span.Link & otlp.Span.Link.$Shape;

            /**
             * Creates a Link message from a plain object. Also converts values to their respective internal types.
             * @param object Plain object
             * @returns Link
             */
            static fromObject(object: { [k: string]: any }): otlp.Span.Link;

            /**
             * Creates a plain object from a Link message. Also converts values to other types if specified.
             * @param message Link
             * @param [options] Conversion options
             * @returns Plain object
             */
            static toObject(message: otlp.Span.Link, options?: $protobuf.IConversionOptions): { [k: string]: any };

            /**
             * Converts this Link to JSON.
             * @returns JSON object
             */
            toJSON(): { [k: string]: any };

            /**
             * Gets the type url for Link
             * @param [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
             * @returns The type url
             */
            static getTypeUrl(prefix?: string): string;
        }

        namespace Link {

            /** Properties of a Link. */
            interface $Properties {

                /** Link traceId */
                traceId?: (Uint8Array|null);

                /** Link spanId */
                spanId?: (Uint8Array|null);

                /** Link traceState */
                traceState?: (string|null);

                /** Link attributes */
                attributes?: (otlp.KeyValue.$Properties[]|null);

                /** Link droppedAttributesCount */
                droppedAttributesCount?: (number|null);

                /** Link flags */
                flags?: (number|null);

                /** Unknown fields preserved while decoding when enabled */
                $unknowns?: Uint8Array[];
            }

            /** Shape of a Link. */
            type $Shape = {
              traceId?: Uint8Array|null;
              spanId?: Uint8Array|null;
              traceState?: string|null;
              attributes?: otlp.KeyValue.$Shape[]|null;
              droppedAttributesCount?: number|null;
              flags?: number|null;
              $unknowns?: Uint8Array[];
            };
        }
    }

    /**
     * Properties of a Status.
     * @deprecated Use otlp.Status.$Properties instead.
     */
    interface IStatus extends otlp.Status.$Properties {
    }

    /** Represents a Status. */
    class Status {

        /**
         * Constructs a new Status.
         * @param [properties] Properties to set
         */
        constructor(properties?: otlp.Status.$Properties);

        /** Unknown fields preserved while decoding when enabled */
        $unknowns?: Uint8Array[];

        /** Status message. */
        message: string;

        /** Status code. */
        code: number;

        /**
         * Encodes the specified Status message. Does not implicitly {@link otlp.Status.verify|verify} messages.
         * @param message Status message or plain object to encode
         * @param [writer] Writer to encode to
         * @returns Writer
         */
        static encode(message: otlp.Status.$Properties, writer?: $protobuf.Writer): $protobuf.Writer;

        /**
         * Decodes a Status message from the specified reader or buffer.
         * @param reader Reader or buffer to decode from
         * @param [length] Message length if known beforehand
         * @returns {otlp.Status & otlp.Status.$Shape} Status
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): otlp.Status & otlp.Status.$Shape;

        /**
         * Creates a Status message from a plain object. Also converts values to their respective internal types.
         * @param object Plain object
         * @returns Status
         */
        static fromObject(object: { [k: string]: any }): otlp.Status;

        /**
         * Creates a plain object from a Status message. Also converts values to other types if specified.
         * @param message Status
         * @param [options] Conversion options
         * @returns Plain object
         */
        static toObject(message: otlp.Status, options?: $protobuf.IConversionOptions): { [k: string]: any };

        /**
         * Converts this Status to JSON.
         * @returns JSON object
         */
        toJSON(): { [k: string]: any };

        /**
         * Gets the type url for Status
         * @param [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns The type url
         */
        static getTypeUrl(prefix?: string): string;
    }

    namespace Status {

        /** Properties of a Status. */
        interface $Properties {

            /** Status message */
            message?: (string|null);

            /** Status code */
            code?: (number|null);

            /** Unknown fields preserved while decoding when enabled */
            $unknowns?: Uint8Array[];
        }

        /** Shape of a Status. */
        type $Shape = otlp.Status.$Properties;
    }

    /**
     * Properties of a RpcStatus.
     * @deprecated Use otlp.RpcStatus.$Properties instead.
     */
    interface IRpcStatus extends otlp.RpcStatus.$Properties {
    }

    /** Represents a RpcStatus. */
    class RpcStatus {

        /**
         * Constructs a new RpcStatus.
         * @param [properties] Properties to set
         */
        constructor(properties?: otlp.RpcStatus.$Properties);

        /** Unknown fields preserved while decoding when enabled */
        $unknowns?: Uint8Array[];

        /** RpcStatus code. */
        code: number;

        /** RpcStatus message. */
        message: string;

        /**
         * Encodes the specified RpcStatus message. Does not implicitly {@link otlp.RpcStatus.verify|verify} messages.
         * @param message RpcStatus message or plain object to encode
         * @param [writer] Writer to encode to
         * @returns Writer
         */
        static encode(message: otlp.RpcStatus.$Properties, writer?: $protobuf.Writer): $protobuf.Writer;

        /**
         * Decodes a RpcStatus message from the specified reader or buffer.
         * @param reader Reader or buffer to decode from
         * @param [length] Message length if known beforehand
         * @returns {otlp.RpcStatus & otlp.RpcStatus.$Shape} RpcStatus
         * @throws {Error} If the payload is not a reader or valid buffer
         * @throws {$protobuf.util.ProtocolError} If required fields are missing
         */
        static decode(reader: ($protobuf.Reader|Uint8Array), length?: number): otlp.RpcStatus & otlp.RpcStatus.$Shape;

        /**
         * Creates a RpcStatus message from a plain object. Also converts values to their respective internal types.
         * @param object Plain object
         * @returns RpcStatus
         */
        static fromObject(object: { [k: string]: any }): otlp.RpcStatus;

        /**
         * Creates a plain object from a RpcStatus message. Also converts values to other types if specified.
         * @param message RpcStatus
         * @param [options] Conversion options
         * @returns Plain object
         */
        static toObject(message: otlp.RpcStatus, options?: $protobuf.IConversionOptions): { [k: string]: any };

        /**
         * Converts this RpcStatus to JSON.
         * @returns JSON object
         */
        toJSON(): { [k: string]: any };

        /**
         * Gets the type url for RpcStatus
         * @param [prefix] Custom type url prefix, defaults to `"type.googleapis.com"`
         * @returns The type url
         */
        static getTypeUrl(prefix?: string): string;
    }

    namespace RpcStatus {

        /** Properties of a RpcStatus. */
        interface $Properties {

            /** RpcStatus code */
            code?: (number|null);

            /** RpcStatus message */
            message?: (string|null);

            /** Unknown fields preserved while decoding when enabled */
            $unknowns?: Uint8Array[];
        }

        /** Shape of a RpcStatus. */
        type $Shape = otlp.RpcStatus.$Properties;
    }
}
