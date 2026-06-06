// Package lexer tokenises OQL (OwlDB Query Language) strings.
package lexer

// TokenType identifies the kind of a lexer token.
type TokenType int

// Token type constants covering all OQL keywords, operators, literals, and punctuation.
const (
	// Literals
	TokInt     TokenType = iota // 42
	TokFloat                    // 3.14
	TokString                   // 'hello'
	TokIdent                    // table_name
	TokBlobHex                  // 0x1F2A

	// Keywords — DDL
	TokCreate
	TokDrop
	TokAlter
	TokTruncate
	TokTable
	TokDatabase
	TokIndex
	TokView
	TokUnique
	TokPrimaryKey
	TokForeignKey
	TokReferences
	TokConstraint
	TokCheck
	TokDefault
	TokNotNull
	TokAutoIncr
	TokIfExists
	TokIfNotExists
	TokCascade
	TokRestrict
	TokNoAction
	TokSetNull
	TokSetDefault
	TokOnDelete
	TokOnUpdate
	TokRestart
	TokIdentity
	TokAdd
	TokColumn
	TokRename
	TokModify
	TokType
	TokWith

	// Keywords — DML
	TokInsert
	TokInsertInto
	TokValues
	TokUpdate
	TokSet
	TokDelete
	TokFrom
	TokUpsert
	TokMerge
	TokUsing
	TokMatched
	TokExcluded
	TokConflict
	TokNothing

	// Keywords — DQL
	TokSelect
	TokDistinct
	TokAs
	TokWhere
	TokAnd
	TokOr
	TokNot
	TokNull
	TokTrue
	TokFalse
	TokIs
	TokIn
	TokLike
	TokBetween
	TokExists
	TokCase
	TokWhen
	TokThen
	TokElse
	TokEnd
	TokJoin
	TokInner
	TokLeft
	TokRight
	TokFull
	TokOuter
	TokCross
	TokNatural
	TokOn
	TokGroupBy
	TokHaving
	TokOrderBy
	TokAsc
	TokDesc
	TokLimit
	TokOffset
	TokUnion
	TokIntersect
	TokExcept
	TokAll

	// Keywords — TCL
	TokBegin
	TokCommit
	TokRollback
	TokSavepoint
	TokRelease
	TokTo
	TokIsolation
	TokRead
	TokWrite
	TokUncommitted
	TokCommitted
	TokRepeatable
	TokSerializable

	// Keywords — DCL
	TokGrant
	TokRevoke
	TokPrivilege
	TokUser
	TokPassword

	// Keywords — Utility
	TokUse
	TokShow
	TokDescribe
	TokPrint
	TokVacuum
	TokVerbose
	TokReturning
	TokExplain
	TokAnalyze
	TokRecursive

	// Prepared statement tokens
	TokPrepare
	TokExecute
	TokDeallocate
	TokParam // ? placeholder

	// Window function tokens
	TokOver
	TokPartition
	TokRows
	TokRange
	TokUnbounded
	TokPreceding
	TokFollowing
	TokCurrentRow

	// Type keywords
	TokIntType
	TokSmallInt
	TokBigInt
	TokFloatType
	TokDouble
	TokDecimal
	TokBoolType
	TokChar
	TokVarchar
	TokText
	TokBlob
	TokDate
	TokTime
	TokDatetime
	TokTimestamp
	TokUUID
	TokJSON

	// Functions / misc keywords
	TokCast
	TokCoalesce
	TokNullif
	TokIfNull
	TokIIF
	TokCount
	TokSum
	TokAvg
	TokMin
	TokMax

	// Operators
	TokEq       // =
	TokNeq      // != or <>
	TokLt       // <
	TokLte      // <=
	TokGt       // >
	TokGte      // >=
	TokPlus     // +
	TokMinus    // -
	TokStar     // *
	TokSlash    // /
	TokPercent  // %
	TokArrow    // ->
	TokDblArrow // ->>
	TokDblColon // ::
	TokConcat   // ||

	// Punctuation
	TokLParen    // (
	TokRParen    // )
	TokComma     // ,
	TokSemicolon // ;
	TokDot       // .
	TokBacktick  // ` (used during scanning, not in final stream)

	// Special
	TokEOF
	TokIllegal
)

// Token is a single lexical token.
type Token struct {
	Type    TokenType
	Literal string // raw text of the token
	Line    int
	Col     int
}

// keywords maps lowercase OQL keywords to their token types.
var keywords = map[string]TokenType{
	// DDL
	"create":     TokCreate,
	"drop":       TokDrop,
	"alter":      TokAlter,
	"truncate":   TokTruncate,
	"table":      TokTable,
	"database":   TokDatabase,
	"index":      TokIndex,
	"view":       TokView,
	"unique":     TokUnique,
	"constraint": TokConstraint,
	"check":      TokCheck,
	"default":    TokDefault,
	"cascade":    TokCascade,
	"restrict":   TokRestrict,
	"add":        TokAdd,
	"column":     TokColumn,
	"rename":     TokRename,
	"modify":     TokModify,
	"type":       TokType,
	"with":       TokWith,
	"restart":    TokRestart,
	"identity":   TokIdentity,
	"autoincr":   TokAutoIncr,
	"references": TokReferences,
	"foreign":    TokForeignKey,
	"primary":    TokPrimaryKey,
	"action":     TokNoAction,
	"nothing":    TokNothing,
	"excluded":   TokExcluded,
	"conflict":   TokConflict,

	// DML
	"insert":  TokInsert,
	"into":    TokInsertInto,
	"values":  TokValues,
	"update":  TokUpdate,
	"set":     TokSet,
	"delete":  TokDelete,
	"from":    TokFrom,
	"upsert":  TokUpsert,
	"merge":   TokMerge,
	"using":   TokUsing,
	"matched": TokMatched,

	// DQL
	"select":    TokSelect,
	"distinct":  TokDistinct,
	"as":        TokAs,
	"where":     TokWhere,
	"and":       TokAnd,
	"or":        TokOr,
	"not":       TokNot,
	"null":      TokNull,
	"true":      TokTrue,
	"false":     TokFalse,
	"is":        TokIs,
	"in":        TokIn,
	"like":      TokLike,
	"between":   TokBetween,
	"exists":    TokExists,
	"case":      TokCase,
	"when":      TokWhen,
	"then":      TokThen,
	"else":      TokElse,
	"end":       TokEnd,
	"join":      TokJoin,
	"inner":     TokInner,
	"left":      TokLeft,
	"right":     TokRight,
	"full":      TokFull,
	"outer":     TokOuter,
	"cross":     TokCross,
	"natural":   TokNatural,
	"on":        TokOn,
	"group":     TokGroupBy,
	"having":    TokHaving,
	"order":     TokOrderBy,
	"asc":       TokAsc,
	"desc":      TokDesc,
	"limit":     TokLimit,
	"offset":    TokOffset,
	"union":     TokUnion,
	"intersect": TokIntersect,
	"except":    TokExcept,
	"all":       TokAll,
	"by":        TokIdent, // "BY" is always part of GROUP BY / ORDER BY — resolved by parser

	// TCL
	"begin":        TokBegin,
	"commit":       TokCommit,
	"rollback":     TokRollback,
	"savepoint":    TokSavepoint,
	"release":      TokRelease,
	"to":           TokTo,
	"isolation":    TokIsolation,
	"read":         TokRead,
	"write":        TokWrite,
	"uncommitted":  TokUncommitted,
	"committed":    TokCommitted,
	"repeatable":   TokRepeatable,
	"serializable": TokSerializable,

	// DCL
	"grant":     TokGrant,
	"revoke":    TokRevoke,
	"privilege": TokPrivilege,
	"user":      TokUser,
	"password":  TokPassword,

	// Utility
	"use":       TokUse,
	"show":      TokShow,
	"describe":  TokDescribe,
	"print":     TokPrint,
	"vacuum":    TokVacuum,
	"verbose":   TokVerbose,
	"returning": TokReturning,
	"explain":   TokExplain,
	"analyze":   TokAnalyze,
	"recursive":   TokRecursive,
	"prepare":     TokPrepare,
	"execute":     TokExecute,
	"deallocate":  TokDeallocate,
	"over":        TokOver,
	"partition":   TokPartition,
	"rows":        TokRows,
	"range":       TokRange,
	"unbounded":   TokUnbounded,
	"preceding":   TokPreceding,
	"following":   TokFollowing,
	"current":     TokIdent, // "CURRENT" resolved by parser as CURRENT ROW
	"row":         TokIdent, // "ROW" resolved by parser
	"databases": TokIdent,
	"tables":    TokIdent,
	"indexes":   TokIdent,

	// Type keywords
	"int":       TokIntType,
	"integer":   TokIntType,
	"smallint":  TokSmallInt,
	"bigint":    TokBigInt,
	"float":     TokFloatType,
	"double":    TokDouble,
	"decimal":   TokDecimal,
	"numeric":   TokDecimal,
	"bool":      TokBoolType,
	"boolean":   TokBoolType,
	"char":      TokChar,
	"varchar":   TokVarchar,
	"text":      TokText,
	"blob":      TokBlob,
	"date":      TokDate,
	"time":      TokTime,
	"datetime":  TokDatetime,
	"timestamp": TokTimestamp,
	"uuid":      TokUUID,
	"json":      TokJSON,

	// Functions
	"cast":     TokCast,
	"coalesce": TokCoalesce,
	"nullif":   TokNullif,
	"ifnull":   TokIfNull,
	"iif":      TokIIF,
	"count":    TokCount,
	"sum":      TokSum,
	"avg":      TokAvg,
	"min":      TokMin,
	"max":      TokMax,

	// Misc parser-resolved words
	"key": TokIdent,
	"if":  TokIdent, // resolved by parser as IF EXISTS / IF NOT EXISTS
	"no":  TokIdent,
	"for": TokIdent,
}

// LookupKeyword returns the keyword token type for s (case-insensitive), or TokIdent.
func LookupKeyword(s string) TokenType {
	lower := toLower(s)
	if tt, ok := keywords[lower]; ok {
		return tt
	}
	return TokIdent
}

func toLower(s string) string {
	b := make([]byte, len(s))
	for i := range s {
		c := s[i]
		if c >= 'A' && c <= 'Z' {
			c += 32
		}
		b[i] = c
	}
	return string(b)
}
